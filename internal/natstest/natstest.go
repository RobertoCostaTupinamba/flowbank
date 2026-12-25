// Package natstest sobe um NATS descartável com deploy/nats/nats.conf e as chaves de make secrets. Só testes o usam.
package natstest

import (
	"bytes"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"flowbank/internal/pki"
)

const (
	image = "nats:2.15.4"
	port  = "4222/tcp"
)

// Server é o broker no ar, vazio: quem cria os fluxos é o teste.
type Server struct {
	address   string // não muda quando o broker volta em outra porta
	ca        []byte
	generated string // a pasta secrets/ de make secrets
	files     map[string][]byte
	container *testcontainers.DockerContainer
	target    atomic.Value
	muted     sync.Map // *atomic.Bool por endereço de quem conectou
}

// Start sobe o broker. confFile é o caminho de deploy/nats/nats.conf.
func Start(t *testing.T, confFile string) *Server {
	t.Helper()
	s := &Server{generated: generate(t)}
	ca, err := pki.NewCA()
	if err != nil {
		t.Fatal(err)
	}
	s.ca = ca.CertPEM
	cert, key, err := ca.Server("localhost") // é por onde os testes entram
	if err != nil {
		t.Fatal(err)
	}
	conf, err := os.ReadFile(confFile) //nolint:gosec // caminho dado pelo próprio teste
	if err != nil {
		t.Fatal(err)
	}
	keys, err := os.ReadFile(filepath.Join(s.generated, "nats_nkeys.conf"))
	if err != nil {
		t.Fatal(err)
	}
	s.files = map[string][]byte{
		"/etc/nats/nats.conf":          conf,
		"/run/secrets/nats_nkeys.conf": keys,
		"/run/secrets/nats.crt":        cert,
		"/run/secrets/nats.key":        key,
	}
	s.launch(t)
	s.address = s.proxy(t)
	return s
}

// launch cria um container novo, sem dados.
func (s *Server) launch(t *testing.T) {
	t.Helper()
	var files []testcontainers.ContainerFile
	for path, content := range s.files {
		files = append(files, testcontainers.ContainerFile{Reader: bytes.NewReader(content), ContainerFilePath: path, FileMode: 0o400})
	}
	var err error
	s.container, err = testcontainers.Run(t.Context(), image,
		testcontainers.WithFiles(files...),
		testcontainers.WithCmd("--config", "/etc/nats/nats.conf"),
		testcontainers.WithExposedPorts(port),
		testcontainers.WithWaitStrategyAndDeadline(2*time.Minute, wait.ForLog("Server is ready")))
	testcontainers.CleanupContainer(t, s.container)
	if err != nil {
		t.Fatal(err)
	}
	s.follow(t)
}

// generate roda o programa de make secrets em uma pasta temporária.
func generate(t *testing.T) (dir string) {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "secrets")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", binary, "flowbank/deploy/secrets").CombinedOutput(); err != nil { //nolint:gosec // argumentos do próprio teste
		t.Fatalf("%v\n%s", err, out)
	}
	cmd := exec.CommandContext(t.Context(), binary) //nolint:gosec // caminho dado pelo próprio teste
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return filepath.Join(root, "secrets")
}

// follow aprende a porta publicada, que muda cada vez que o container volta.
func (s *Server) follow(t *testing.T) {
	t.Helper()
	target, err := s.container.PortEndpoint(t.Context(), port, "")
	if err != nil {
		t.Fatal(err)
	}
	s.target.Store(target)
}

// proxy repassa um endereço fixo ao container. Com ele parado, recusa a conexão.
func (s *Server) proxy(t *testing.T) (address string) {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = client.Close() }()
				server, err := net.Dial("tcp", s.target.Load().(string)) //nolint:errcheck,noctx // só guarda string; termina com a conexão
				if err != nil {
					return
				}
				muted := new(atomic.Bool)
				s.muted.Store(client.RemoteAddr().String(), muted)
				go func() {
					_, _ = io.Copy(&line{server, muted}, client)
					_ = server.Close()
				}()
				_, _ = io.Copy(&line{client, muted}, server)
				_ = server.Close()
			}()
		}
	}()
	_, p, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return "localhost:" + p
}

// line descarta o que passa por ela depois de muda.
type line struct {
	io.Writer
	muted *atomic.Bool
}

func (l *line) Write(b []byte) (int, error) {
	if l.muted.Load() {
		return len(b), nil
	}
	return l.Writer.Write(b)
}

// Mute deixa muda, nos dois sentidos e sem fechar, a conexão cujo LocalAddr é o dado, como um cabo cortado. As
// outras e as novas seguem normais.
func (s *Server) Mute(t *testing.T, localAddr string) {
	t.Helper()
	muted, found := s.muted.Load(localAddr)
	if !found {
		t.Fatalf("no connection from %q", localAddr)
	}
	muted.(*atomic.Bool).Store(true) //nolint:errcheck // só guarda este tipo
}

// Addr devolve o endereço, "localhost:porta", que continua o mesmo depois de Stop e Resume.
func (s *Server) Addr() string { return s.address }

// Secrets junta a dir a autoridade deste broker e as chaves dos serviços, e aponta SECRETS_DIR e NATS_URL para
// eles até o fim do teste. dir pode ser a pasta de pgtest.Server.Secrets.
func (s *Server) Secrets(t *testing.T, dir string) {
	t.Helper()
	ca, err := os.ReadFile(filepath.Join(dir, "ca.crt")) //nolint:gosec // caminho dado pelo próprio teste
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	files := map[string][]byte{"ca.crt": append(ca, s.ca...)}
	for _, service := range []string{"core-worker", "audit", "risk", "nats-setup"} {
		if files["nkey_"+service], err = os.ReadFile(filepath.Join(s.generated, "nkey_"+service)); err != nil { //nolint:gosec // caminho dado pelo próprio teste
			t.Fatal(err)
		}
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("SECRETS_DIR", dir)
	t.Setenv("NATS_URL", "tls://"+s.address)
}

// Stop derruba o broker, que guarda os dados.
func (s *Server) Stop(t *testing.T) {
	t.Helper()
	timeout := 10 * time.Second
	if err := s.container.Stop(t.Context(), &timeout); err != nil {
		t.Fatal(err)
	}
}

// Resume traz de volta o broker parado por Stop.
func (s *Server) Resume(t *testing.T) {
	t.Helper()
	if err := s.container.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.follow(t)
}

// Wipe perde o volume: o broker volta vazio, sem fluxos, no mesmo endereço e com as mesmas chaves.
func (s *Server) Wipe(t *testing.T) {
	t.Helper()
	if err := s.container.Terminate(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.launch(t)
}

// Logs devolve o que o broker escreveu.
func (s *Server) Logs(t *testing.T) string {
	t.Helper()
	logs, err := s.container.Logs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = logs.Close() }()
	var out strings.Builder
	if _, err := io.Copy(&out, logs); err != nil {
		t.Fatal(err)
	}
	return out.String()
}
