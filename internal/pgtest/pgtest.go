// Package pgtest sobe um PostgreSQL descartável com os papéis reais de deploy/. Só testes o usam.
package pgtest

import (
	"bytes"
	"context"
	"crypto/rand"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"flowbank/internal/pki"
)

const image = "postgres:18.7"

// Server é o banco no ar, com uma senha sorteada para cada papel.
type Server struct {
	addr, database string
	passwords      map[string]string
	ca             []byte
	container      *testcontainers.DockerContainer
}

// startWithTLS entrega a chave ao usuário postgres, porque o servidor recusa uma que outros possam ler.
const startWithTLS = `install -o postgres -g postgres -m 0600 -t /etc/postgresql /run/tls/server.crt /run/tls/server.key
exec docker-entrypoint.sh postgres -c ssl=on -c ssl_cert_file=/etc/postgresql/server.crt -c ssl_key_file=/etc/postgresql/server.key`

// Start monta initScript e os segredos db_<papel> como em produção e espera o banco aceitar conexões.
func Start(t *testing.T, initScript, database string, roles ...string) *Server {
	t.Helper()
	s := &Server{database: database, passwords: map[string]string{}}
	var secrets []testcontainers.ContainerFile
	for _, role := range append([]string{"postgres"}, roles...) {
		s.passwords[role] = rand.Text()
		secrets = append(secrets, secret(role, s.passwords[role], 0o444))
	}
	ca, err := pki.NewCA()
	if err != nil {
		t.Fatal(err)
	}
	s.ca = ca.CertPEM
	cert, key, err := ca.Server("localhost") // é por onde o testcontainers publica a porta
	if err != nil {
		t.Fatal(err)
	}
	secrets = append(secrets,
		testcontainers.ContainerFile{Reader: bytes.NewReader(cert), ContainerFilePath: "/run/tls/server.crt", FileMode: 0o400},
		testcontainers.ContainerFile{Reader: bytes.NewReader(key), ContainerFilePath: "/run/tls/server.key", FileMode: 0o400})
	c, err := run(t, initScript, secrets,
		testcontainers.WithEntrypoint("bash", "-ec", startWithTLS),
		testcontainers.WithExposedPorts("5432/tcp"),
		testcontainers.WithWaitStrategyAndDeadline(2*time.Minute,
			// A imagem sobe um servidor temporário para o init.sh; o segundo aviso é o do definitivo.
			wait.ForLog("database system is ready to accept connections").WithOccurrence(2),
			wait.ForListeningPort("5432/tcp")))
	if err != nil {
		t.Fatal(err)
	}
	s.container = c
	if s.addr, err = c.PortEndpoint(t.Context(), "5432/tcp", ""); err != nil {
		t.Fatal(err)
	}
	return s
}

func secret(role, content string, mode int64) testcontainers.ContainerFile {
	return testcontainers.ContainerFile{Reader: strings.NewReader(content), ContainerFilePath: "/run/secrets/db_" + role, FileMode: mode}
}

// run cria o container com o init.sh e os segredos dados, e o remove no fim do teste.
func run(t *testing.T, initScript string, secrets []testcontainers.ContainerFile, opts ...testcontainers.ContainerCustomizer) (*testcontainers.DockerContainer, error) {
	t.Helper()
	script, err := os.ReadFile(initScript)
	if err != nil {
		t.Fatal(err)
	}
	c, err := testcontainers.Run(t.Context(), image, append([]testcontainers.ContainerCustomizer{
		testcontainers.WithEnv(map[string]string{"POSTGRES_PASSWORD_FILE": "/run/secrets/db_postgres"}), //nolint:gosec // é o caminho do arquivo, não a senha
		testcontainers.WithFiles(append(secrets, testcontainers.ContainerFile{
			Reader:            bytes.NewReader(script),
			ContainerFilePath: "/docker-entrypoint-initdb.d/init.sh",
			FileMode:          0o755,
		})...),
	}, opts...)...)
	testcontainers.CleanupContainer(t, c)
	return c, err
}

// Addr devolve o endereço publicado, "localhost:porta".
func (s *Server) Addr() string { return s.addr }

// Secrets grava ca.crt e as senhas em uma pasta temporária e a põe em SECRETS_DIR até o fim do teste.
func (s *Server) Secrets(t *testing.T) (dir string) {
	t.Helper()
	dir = t.TempDir()
	files := map[string][]byte{"ca.crt": s.ca}
	for role, password := range s.passwords {
		files["db_"+role] = []byte(password)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("SECRETS_DIR", dir)
	return dir
}

// URL devolve o endereço de conexão do papel, sem TLS, com o esquema pedido ("postgres" ou "pgx5").
func (s *Server) URL(scheme, role string) string {
	u := url.URL{Scheme: scheme, User: url.UserPassword(role, s.passwords[role]),
		Host: s.addr, Path: s.database, RawQuery: "sslmode=disable"}
	return u.String()
}

// Connect abre uma conexão como o papel e a fecha no fim do teste.
func (s *Server) Connect(t *testing.T, role string) *pgx.Conn {
	t.Helper()
	c, err := pgx.Connect(t.Context(), s.URL("postgres", role))
	if err != nil {
		t.Fatalf("connect as %s: %v", role, err)
	}
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	return c
}
