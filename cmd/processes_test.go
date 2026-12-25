// Package cmd_test roda os binários dos quatro serviços contra bancos e broker reais.
package cmd_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base32"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"flowbank/audit"
	"flowbank/core"
	"flowbank/internal/natstest"
	"flowbank/internal/pgtest"
	"flowbank/internal/pki"
	"flowbank/pkg/platform/bus"
	"flowbank/pkg/platform/totp"
	"flowbank/provider"
	"flowbank/risk"
)

// O que servicos.md dá a cada processo. mfa_key também vai para core-migrate, que roda admin create.
var secretsOf = map[string][]string{
	"core api":       {"ca.crt", "db_core_api", "mfa_key", "browser_key_app"},
	"core admin":     {"ca.crt", "db_core_admin", "mfa_key", "browser_key_admin"},
	"core worker":    {"ca.crt", "db_core_worker", "nkey_core-worker", "core-worker.crt", "core-worker.key", "core-worker-client.crt", "core-worker-client.key", "webhook.pub"},
	"core migrate":   {"ca.crt", "db_core_owner", "mfa_key"},
	"nats-setup":     {"ca.crt", "nkey_nats-setup"},
	"provider serve": {"ca.crt", "provider.crt", "provider.key", "webhook.key"},
	"audit serve":    {"ca.crt", "db_audit_app", "db_core_auditor", "nkey_audit", "audit-client.crt", "audit-client.key", "checkpoint.key"},
	"audit migrate":  {"ca.crt", "db_audit_owner"},
	"risk serve":     {"ca.crt", "nkey_risk"},
}

// world é tudo de que os processos precisam no ar.
type world struct {
	core, audit   *pgtest.Server
	broker        *natstest.Server
	binaries, all string // pastas: um binário por serviço, e todos os segredos
	web           string
	ca            []byte
}

// startWorld compila os quatro serviços e sobe os bancos e o broker, ainda sem as migrações e os fluxos: quem os cria são
// core migrate e core nats-setup.
func startWorld(t *testing.T) *world {
	t.Helper()
	w := &world{binaries: t.TempDir(), all: t.TempDir(), web: t.TempDir()}
	var wg sync.WaitGroup
	for _, service := range []string{"core", "provider", "audit", "risk"} {
		wg.Go(func() {
			out, err := exec.CommandContext(t.Context(), "go", "build", "-race", "-o", filepath.Join(w.binaries, service), "flowbank/cmd/"+service).CombinedOutput() //nolint:gosec // argumentos do próprio teste
			if err != nil {
				t.Errorf("%v\n%s", err, out)
			}
		})
	}
	wg.Wait()
	if t.Failed() {
		t.FailNow()
	}
	w.core = pgtest.Start(t, "../deploy/postgres-core/init.sh", "flowbank", "core_owner", "core_api", "core_admin", "core_worker", "core_auditor")
	w.audit = pgtest.Start(t, "../deploy/postgres-audit/init.sh", "audit", "audit_owner", "audit_app")
	w.broker = natstest.Start(t, "../deploy/nats/nats.conf")

	ca, err := pki.NewCA()
	if err != nil {
		t.Fatal(err)
	}
	authorities := ca.CertPEM
	for _, dir := range []string{w.core.Secrets(t), w.audit.Secrets(t)} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			content := read(t, filepath.Join(dir, e.Name()))
			if e.Name() == "ca.crt" {
				authorities = append(authorities, content...)
				continue
			}
			w.write(t, e.Name(), content)
		}
	}
	w.write(t, "ca.crt", authorities)
	w.broker.Secrets(t, w.all) // acrescenta a autoridade do broker
	w.ca = read(t, filepath.Join(w.all, "ca.crt"))
	for name, issue := range map[string]func(string) ([]byte, []byte, error){
		"core-worker": ca.Server, "provider": ca.Server, "core-worker-client": ca.Client, "audit-client": ca.Client,
	} {
		subject := name
		if !strings.HasSuffix(name, "-client") {
			subject = "localhost"
		}
		cert, key, err := issue(subject)
		if err != nil {
			t.Fatal(err)
		}
		w.write(t, name+".crt", cert)
		w.write(t, name+".key", key)
	}
	for _, name := range []string{"mfa_key", "browser_key_app", "browser_key_admin", "checkpoint.key"} {
		w.write(t, name, bytes.Repeat([]byte("k"), 32))
	}
	w.webhookKeys(t)
	if err := os.WriteFile(filepath.Join(w.web, "index.html"), []byte("the app"), 0o600); err != nil {
		t.Fatal(err)
	}
	return w
}

// webhookKeys grava um par Ed25519 no formato de deploy/secrets.
func (w *world) webhookKeys(t *testing.T) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	privateDER, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	publicDER, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	w.write(t, "webhook.key", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateDER}))
	w.write(t, "webhook.pub", pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicDER}))
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return content
}

func (w *world) write(t *testing.T, name string, content []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(w.all, name), content, 0o600); err != nil {
		t.Fatal(err)
	}
}

// secrets monta uma pasta só com os segredos do processo.
func (w *world) secrets(t *testing.T, process string) string {
	t.Helper()
	names, ok := secretsOf[process]
	if !ok {
		t.Fatalf("no secrets listed for %q", process)
	}
	dir := t.TempDir()
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), read(t, filepath.Join(w.all, name)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// running é um processo no ar.
type running struct {
	cmd            *exec.Cmd
	in             io.WriteCloser
	out, errOut    *output
	addr, internal string
	began          time.Time
	exited         chan struct{}
}

type output struct {
	sync.Mutex
	content bytes.Buffer // sem embutir: o ReadFrom dele escaparia da trava
}

func (o *output) Write(b []byte) (int, error) { o.Lock(); defer o.Unlock(); return o.content.Write(b) }
func (o *output) text() string                { o.Lock(); defer o.Unlock(); return o.content.String() }

// start roda o comando com a pasta de segredos e, no ambiente, só o que está aqui e em env.
func (w *world) start(t *testing.T, secrets, command string, env ...string) *running {
	t.Helper()
	args := strings.Fields(command)
	r := &running{addr: freeAddr(t), internal: freeAddr(t), out: &output{}, errOut: &output{}, began: time.Now(), exited: make(chan struct{})}
	r.cmd = exec.Command(filepath.Join(w.binaries, args[0]), args...) //nolint:gosec,noctx // quem o encerra é o teste
	r.cmd.Env = append([]string{
		"SECRETS_DIR=" + secrets, "HTTP_ADDR=" + r.addr, "INTERNAL_ADDR=" + r.internal,
		"CORE_DB_HOST=" + w.core.Addr(), "AUDIT_DB_HOST=" + w.audit.Addr(), "NATS_URL=tls://" + w.broker.Addr(),
		"DATA_FILE=" + filepath.Join(t.TempDir(), "data.db"), "WEB_DIR=" + w.web,
	}, env...)
	r.cmd.Stdout, r.cmd.Stderr = r.out, r.errOut
	var err error
	if r.in, err = r.cmd.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	if err := r.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { _ = r.cmd.Wait(); close(r.exited) }()
	t.Cleanup(func() {
		_ = r.cmd.Process.Kill()
		<-r.exited
		if t.Failed() {
			t.Logf("%s:\n%s%s", command, r.out.text(), r.errOut.text())
		}
	})
	return r
}

func (r *running) signal(t *testing.T, s syscall.Signal) {
	t.Helper()
	if err := r.cmd.Process.Signal(s); err != nil {
		t.Fatal(err)
	}
}

// wantExit espera o processo terminar com code.
func (r *running) wantExit(t *testing.T, code int, limit time.Duration) {
	t.Helper()
	select {
	case <-r.exited:
		if got := r.cmd.ProcessState.ExitCode(); got != code {
			t.Errorf("%v: exit code %d, want %d", r.cmd.Args[1:], got, code)
		}
	case <-time.After(limit):
		t.Fatalf("%v: still running after %v", r.cmd.Args[1:], limit)
	}
}

func (r *running) alive() bool {
	select {
	case <-r.exited:
		return false
	default:
		return true
	}
}

func eventually(t *testing.T, limit time.Duration, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(limit); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not after %v", what, limit)
		}
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	return "localhost:" + port
}

// get devolve 0 se ninguém responder.
func (w *world) get(t *testing.T, method, url string) (status int, body string) {
	t.Helper()
	return w.send(t, method, url, "")
}

// send é get com um corpo.
func (w *world) send(t *testing.T, method, url, content string) (status int, body string) {
	t.Helper()
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(w.ca)
	transport := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots}, DisableKeepAlives: true}
	request, err := http.NewRequestWithContext(t.Context(), method, url, strings.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	response, err := (&http.Client{Transport: transport, Timeout: 5 * time.Second}).Do(request)
	if err != nil {
		return 0, err.Error()
	}
	defer func() { _ = response.Body.Close() }()
	answer, _ := io.ReadAll(response.Body)
	return response.StatusCode, string(answer)
}

func (w *world) ready(t *testing.T, url string) {
	t.Helper()
	eventually(t, 20*time.Second, url, func() bool { status, _ := w.get(t, http.MethodGet, url); return status == http.StatusOK })
}

func (w *world) want(t *testing.T, method, url string, status int, text string) {
	t.Helper()
	if got, body := w.get(t, method, url); got != status || !strings.Contains(body, text) {
		t.Errorf("%s %s: got %d, %q; want %d and %q", method, url, got, body, status, text)
	}
}

func count(t *testing.T, c *pgx.Conn, query string, args ...any) (n int) {
	t.Helper()
	if err := c.QueryRow(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// forward repassa um endereço ao broker ou ao banco. Só passa a aceitar conexões quando open é chamada.
func forward(t *testing.T, target string) (addr string, open func()) {
	t.Helper()
	addr = freeAddr(t)
	return addr, func() {
		l, err := (&net.ListenConfig{}).Listen(context.WithoutCancel(t.Context()), "tcp", addr)
		if err != nil {
			t.Error(err)
			return
		}
		t.Cleanup(func() { _ = l.Close() })
		go func() {
			for {
				near, err := l.Accept()
				if err != nil {
					return
				}
				far, err := net.Dial("tcp", target) //nolint:noctx // termina com a conexão
				if err != nil {
					_ = near.Close()
					continue
				}
				go func() { _, _ = io.Copy(far, near); _ = far.Close() }()
				go func() { _, _ = io.Copy(near, far); _ = near.Close() }()
			}
		}()
	}
}

func TestProcesses(t *testing.T) {
	w := startWorld(t)
	owner, auditOwner := w.core.Connect(t, "core_owner"), w.audit.Connect(t, "audit_owner")

	ok := t.Run("migrate, twice at once and once more", func(t *testing.T) {
		for service, c := range map[string]*pgx.Conn{"core": owner, "audit": auditOwner} {
			secrets := w.secrets(t, service+" migrate")
			one, two := w.start(t, secrets, service+" migrate"), w.start(t, secrets, service+" migrate")
			one.wantExit(t, 0, time.Minute)
			two.wantExit(t, 0, time.Minute)
			w.start(t, secrets, service+" migrate").wantExit(t, 0, time.Minute)
			if n := count(t, c, "SELECT count(*) FROM schema_migrations WHERE version = 1 AND NOT dirty"); n != 1 {
				t.Errorf("%s: %d clean rows in schema_migrations, want 1", service, n)
			}
		}
	})
	ok = t.Run("nats-setup", func(t *testing.T) {
		secrets := w.secrets(t, "nats-setup")
		for range 2 {
			w.start(t, secrets, "core nats-setup").wantExit(t, 0, 20*time.Second)
		}
		w.start(t, secrets, "core reset-reader risk").wantExit(t, 0, 20*time.Second)
		unknown := w.start(t, secrets, "core reset-reader nobody")
		unknown.wantExit(t, 1, 20*time.Second)
		if !strings.Contains(unknown.out.text(), `não existe o leitor \"nobody\"`) {
			t.Error("the error does not say which reader")
		}
	}) && ok
	if !ok {
		t.FailNow() // o resto precisa dos dois
	}

	t.Run("each process with its own secrets, until SIGTERM", func(t *testing.T) {
		stop := func(t *testing.T, r *running) {
			t.Helper()
			r.signal(t, syscall.SIGTERM)
			r.wantExit(t, 0, 8*time.Second)
			if text := r.errOut.text(); text != "" {
				t.Errorf("wrote on stderr: %s", text)
			}
		}
		connected := func(c *pgx.Conn, role string) func() bool {
			return func() bool { return count(t, c, "SELECT count(*) FROM pg_stat_activity WHERE usename = $1", role) > 0 }
		}
		for _, command := range []string{"core api", "core admin"} {
			t.Run(command, func(t *testing.T) {
				r := w.start(t, w.secrets(t, command), command)
				url := "http://" + r.addr
				w.ready(t, url+"/readyz")
				w.want(t, http.MethodGet, url+"/healthz", http.StatusOK, "")
				w.want(t, http.MethodGet, url+"/", http.StatusOK, "the app")
				w.want(t, http.MethodGet, url+"/v1/me", http.StatusUnauthorized, "unauthenticated")
				stop(t, r)
			})
		}
		t.Run("core api without the app", func(t *testing.T) {
			r := w.start(t, w.secrets(t, "core api"), "core api", "WEB_DIR=")
			w.ready(t, "http://"+r.addr+"/readyz")
			w.want(t, http.MethodGet, "http://"+r.addr+"/", http.StatusNotFound, "")
			stop(t, r)
		})
		t.Run("core worker", func(t *testing.T) {
			r := w.start(t, w.secrets(t, "core worker"), "core worker")
			url := "https://" + r.internal
			w.ready(t, url+"/readyz")
			w.want(t, http.MethodGet, url+"/healthz", http.StatusOK, "")
			// Grande demais, o aviso é recusado antes de qualquer outra conferência: basta para saber que a rota existe.
			if status, body := w.send(t, http.MethodPost, url+"/webhooks/provider", strings.Repeat("a", 16<<10+1)); status != http.StatusBadRequest || !strings.Contains(body, "invalid_request") {
				t.Errorf("webhook: got %d, %q; want 400 invalid_request", status, body)
			}
			w.want(t, http.MethodGet, url+"/v1/me", http.StatusNotFound, "not_found")
			eventually(t, 10*time.Second, "publisher lock", func() bool {
				return count(t, owner, "SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND database = (SELECT oid FROM pg_database WHERE datname = 'flowbank')") == 1
			})
			// O leitor dos retornos guarda em dead_messages o que não consegue ler.
			nc, js, err := bus.Connect(t.Context(), "risk")
			if err != nil {
				t.Fatal(err)
			}
			defer nc.Close()
			eventually(t, 10*time.Second, "connection of risk", nc.IsConnected)
			if _, err := js.Publish(t.Context(), "risk.alert.raised.v1", []byte("not an event")); err != nil {
				t.Fatal(err)
			}
			eventually(t, 10*time.Second, "feedback reader", func() bool {
				return count(t, owner, "SELECT count(*) FROM dead_messages WHERE consumer = 'core' AND payload = 'not an event'") == 1
			})
			stop(t, r)
		})
		t.Run("provider serve", func(t *testing.T) {
			r := w.start(t, w.secrets(t, "provider serve"), "provider serve")
			w.ready(t, "http://"+r.addr+"/")
			stop(t, r)
		})
		t.Run("audit serve", func(t *testing.T) {
			r := w.start(t, w.secrets(t, "audit serve"), "audit serve")
			eventually(t, 20*time.Second, "audit database", connected(auditOwner, "audit_app"))
			eventually(t, 20*time.Second, "core database", connected(owner, "core_auditor"))
			eventually(t, 20*time.Second, "broker", func() bool { return strings.Contains(r.out.text(), `"msg":"pronto"`) })
			stop(t, r)
		})
		t.Run("risk serve", func(t *testing.T) {
			r := w.start(t, w.secrets(t, "risk serve"), "risk serve")
			eventually(t, 20*time.Second, "broker", func() bool { return strings.Contains(r.out.text(), `"msg":"pronto"`) })
			stop(t, r)
		})
	})

	t.Run("refuses the secrets of another", func(t *testing.T) {
		for command, tc := range map[string]struct{ other, missing string }{
			"core api":        {"core admin", "db_core_api"},
			"core admin":      {"core api", "db_core_admin"},
			"core worker":     {"core api", "core-worker.crt"},
			"core migrate":    {"core worker", "db_core_owner"},
			"core nats-setup": {"core worker", "nkey_nats-setup"},
			"provider serve":  {"core worker", "provider.crt"},
			"audit serve":     {"audit migrate", "nkey_audit"},
			"audit migrate":   {"audit serve", "db_audit_owner"},
			"risk serve":      {"audit serve", "nkey_risk"},
		} {
			r := w.start(t, w.secrets(t, tc.other), command)
			r.wantExit(t, 1, 10*time.Second)
			if !strings.Contains(r.out.text(), tc.missing) {
				t.Errorf("%s: the error does not name %s: %s", command, tc.missing, r.out.text())
			}
		}
		// O papel de outro em um arquivo com o nome certo.
		secrets := w.secrets(t, "core api")
		if err := os.WriteFile(filepath.Join(secrets, "db_core_api"), read(t, filepath.Join(w.all, "db_core_admin")), 0o600); err != nil {
			t.Fatal(err)
		}
		w.start(t, secrets, "core api").wantExit(t, 1, 10*time.Second)
	})

	t.Run("refuses a role that is not its own", func(t *testing.T) {
		super := w.core.Connect(t, "postgres")
		exec := func(sql string) {
			t.Helper()
			if _, err := super.Exec(context.WithoutCancel(t.Context()), sql); err != nil {
				t.Fatal(err)
			}
		}
		exec("GRANT core_admin TO core_api")
		exec("ALTER ROLE core_api SET role = core_admin")
		r := w.start(t, w.secrets(t, "core api"), "core api")
		r.wantExit(t, 1, 10*time.Second)
		if !strings.Contains(r.out.text(), "papel de banco errado") {
			t.Error("the error does not talk about the role")
		}
		exec("ALTER ROLE core_api RESET role")
		exec("REVOKE core_admin FROM core_api")
	})

	t.Run("refuses a bad setting", func(t *testing.T) {
		for _, tc := range []struct{ command, setting string }{
			{"core api", "HTTP_ADDR=18080"}, {"core api", "CORE_DB_HOST=a:b"}, {"core api", "WEB_DIR=/does/not/exist"}, {"core api", "WEB_DIR=/none/user:hunter2@host"}, {"core api", "CORE_DB_HOST=postgres://core_api:hunter2@db/flowbank"},
			{"core admin", "HTTP_ADDR=:x"}, {"core admin", "WEB_DIR=" + t.TempDir()}, // sem index.html
			{"core worker", "WEBHOOK_DESTINATION="}, {"core worker", "WEBHOOK_DESTINATION=a.b"},
			{"provider serve", "WEBHOOK_DESTINATION="}, {"provider serve", "WEBHOOK_DESTINATION=a.b"},
			{"core worker", "INTERNAL_ADDR=:x"}, {"core worker", "NATS_URL=http://nats"}, {"core worker", "CORE_DB_HOST=/x"},
			{"core migrate", "CORE_DB_HOST=/x"}, {"nats-setup", "NATS_URL=tls://"},
			{"provider serve", "HTTP_ADDR=x"}, {"provider serve", "INTERNAL_ADDR=x"}, {"provider serve", "DATA_FILE=/does/not/exist/x.db"},
			{"audit serve", "AUDIT_DB_HOST=/x"}, {"audit serve", "CORE_DB_HOST=/x"}, {"audit serve", "NATS_URL=:"},
			{"audit migrate", "AUDIT_DB_HOST=/x"}, {"risk serve", "DATA_FILE=/does/not/exist/x.db"}, {"risk serve", "NATS_URL=nats"},
		} {
			command := tc.command
			if command == "nats-setup" {
				command = "core nats-setup"
			}
			r := w.start(t, w.secrets(t, tc.command), command, tc.setting)
			r.wantExit(t, 1, 10*time.Second)
			if name, _, _ := strings.Cut(tc.setting, "="); !strings.Contains(r.out.text(), name) {
				t.Errorf("%s with %s: the error does not name the variable", tc.command, tc.setting)
			}
			if strings.Contains(r.out.text(), "hunter2") {
				t.Errorf("%s with %s: the error repeats the password", tc.command, tc.setting)
			}
		}
	})

	t.Run("administrators from the terminal", func(t *testing.T) { testAdmin(t, w, owner) })

	t.Run("slow", func(t *testing.T) { // cada um espera a sua vez no relógio, não no processador
		t.Run("SIGTERM lets a request finish", func(t *testing.T) {
			t.Parallel()
			r := w.start(t, w.secrets(t, "core api"), "core api")
			w.ready(t, "http://"+r.addr+"/readyz")
			c := w.halfRequest(t, r.addr)
			r.signal(t, syscall.SIGTERM)
			eventually(t, 5*time.Second, "refusal of new connections", func() bool {
				other, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", r.addr)
				if err == nil {
					_ = other.Close()
				}
				return errors.Is(err, syscall.ECONNREFUSED)
			})
			time.Sleep(time.Second) // ainda em andamento bem depois do sinal
			if _, err := io.WriteString(c, "}"); err != nil {
				t.Fatal(err)
			}
			response, err := http.ReadResponse(bufio.NewReader(c), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = response.Body.Close() }()
			// Só quem leu até o último byte sabe que é JSON e que o nome não é texto. A operação não chega a rodar.
			if body, err := io.ReadAll(response.Body); err != nil || response.StatusCode != http.StatusUnprocessableEntity ||
				!json.Valid(body) || !strings.Contains(string(body), "display_name") {
				t.Errorf("got %d, %q, %v; want the whole 422", response.StatusCode, body, err)
			}
			r.wantExit(t, 0, 5*time.Second)
		})
		t.Run("the server does not cut the 503 of a request that takes too long", func(t *testing.T) {
			t.Parallel()
			r := w.start(t, w.secrets(t, "core api"), "core api")
			w.ready(t, "http://"+r.addr+"/readyz")
			response, err := http.ReadResponse(bufio.NewReader(w.halfRequest(t, r.addr)), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = response.Body.Close() }()
			if body, err := io.ReadAll(response.Body); err != nil || response.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(body), "temporarily_unavailable") {
				t.Errorf("got %d, %q, %v; want the whole 503", response.StatusCode, body, err)
			}
		})
		t.Run("SIGTERM does not wait for a stuck request", func(t *testing.T) {
			t.Parallel()
			r := w.start(t, w.secrets(t, "core api"), "core api")
			w.ready(t, "http://"+r.addr+"/readyz")
			w.halfRequest(t, r.addr)
			asked := time.Now()
			r.signal(t, syscall.SIGTERM)
			r.wantExit(t, 0, 20*time.Second)
			if took := time.Since(asked); took > 13*time.Second {
				t.Errorf("took %v", took)
			}
		})
		t.Run("a body that never ends does not hold the health check", func(t *testing.T) {
			t.Parallel()
			nowhere, _ := forward(t, "") // com o broker, publicaria os eventos de que outro caso precisa
			r := w.start(t, w.secrets(t, "core worker"), "core worker", "NATS_URL=tls://"+nowhere)
			w.ready(t, "https://"+r.internal+"/readyz")
			roots := x509.NewCertPool()
			roots.AppendCertsFromPEM(w.ca)
			for _, path := range []string{"/healthz", "/readyz"} {
				t.Run(path, func(t *testing.T) {
					t.Parallel()
					c, err := (&tls.Dialer{Config: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots}}).DialContext(t.Context(), "tcp", r.internal)
					if err != nil {
						t.Fatal(err)
					}
					defer func() { _ = c.Close() }()
					_ = c.SetDeadline(time.Now().Add(13 * time.Second))
					if _, err := io.WriteString(c, "GET "+path+" HTTP/1.1\r\nHost: x\r\nContent-Length: 9\r\n\r\nabc"); err != nil {
						t.Fatal(err)
					}
					response, err := http.ReadResponse(bufio.NewReader(c), nil)
					if err != nil {
						t.Fatal(err)
					}
					_ = response.Body.Close()
				})
			}
		})
		t.Run("a second signal ends it at once", func(t *testing.T) {
			t.Parallel()
			r := w.start(t, w.secrets(t, "core api"), "core api")
			w.ready(t, "http://"+r.addr+"/readyz")
			w.halfRequest(t, r.addr)
			r.signal(t, syscall.SIGTERM)
			time.Sleep(time.Second)
			if !r.alive() {
				t.Fatal("did not wait for the request")
			}
			r.signal(t, syscall.SIGINT)
			r.wantExit(t, -1, 2*time.Second) // morto pelo sinal
		})
		t.Run("SIGTERM while waiting for the database", func(t *testing.T) {
			t.Parallel()
			nowhere, _ := forward(t, "")
			r := w.start(t, w.secrets(t, "core api"), "core api", "CORE_DB_HOST="+nowhere)
			time.Sleep(2 * time.Second)
			r.signal(t, syscall.SIGTERM)
			r.wantExit(t, 0, 5*time.Second)
		})
		t.Run("a database that starts later", func(t *testing.T) {
			t.Parallel()
			addr, open := forward(t, w.core.Addr())
			r := w.start(t, w.secrets(t, "core api"), "core api", "CORE_DB_HOST="+addr)
			time.Sleep(3 * time.Second)
			open()
			w.ready(t, "http://"+r.addr+"/readyz")
		})
		t.Run("a broker that starts later", func(t *testing.T) {
			t.Parallel()
			addr, open := forward(t, w.broker.Addr())
			r := w.start(t, w.secrets(t, "risk serve"), "risk serve", "NATS_URL=tls://"+addr)
			time.Sleep(3 * time.Second)
			open()
			eventually(t, 20*time.Second, "risk", func() bool { return strings.Contains(r.out.text(), `"msg":"pronto"`) })
		})
		for command, setting := range map[string]string{
			"core api": "CORE_DB_HOST", "core worker": "CORE_DB_HOST", "core migrate": "CORE_DB_HOST", "audit migrate": "AUDIT_DB_HOST",
			"audit serve": "NATS_URL", "risk serve": "NATS_URL", "nats-setup": "NATS_URL",
		} {
			t.Run(command+" without "+setting, func(t *testing.T) {
				t.Parallel()
				nowhere, _ := forward(t, "")
				if setting == "NATS_URL" {
					nowhere = "tls://" + nowhere
				}
				secrets := w.secrets(t, command)
				if command == "nats-setup" {
					command = "core nats-setup"
				}
				r := w.start(t, secrets, command, setting+"="+nowhere)
				r.wantExit(t, 1, 45*time.Second)
				if took := time.Since(r.began); took < 28*time.Second || !strings.Contains(r.out.text(), "não respondeu") {
					t.Errorf("gave up after %v; want about 30 s and a clear reason", took)
				}
			})
		}
		t.Run("core worker without NATS keeps going", func(t *testing.T) {
			t.Parallel()
			owner := w.core.Connect(t, "core_owner") // a outra é de quem roda ao mesmo tempo
			waiting := func() int { return count(t, owner, "SELECT count(*) FROM outbox_events WHERE published_at IS NULL") }
			if waiting() == 0 {
				t.Fatal("no event to publish")
			}
			addr, open := forward(t, w.broker.Addr())
			r := w.start(t, w.secrets(t, "core worker"), "core worker", "NATS_URL=tls://"+addr)
			w.ready(t, "https://"+r.internal+"/readyz")
			time.Sleep(time.Until(r.began.Add(33 * time.Second)))
			if !r.alive() || waiting() == 0 {
				t.Fatalf("alive: %v, events waiting: %d", r.alive(), waiting())
			}
			w.want(t, http.MethodGet, "https://"+r.internal+"/readyz", http.StatusOK, "")
			open()
			eventually(t, 20*time.Second, "publication", func() bool { return waiting() == 0 })
			r.signal(t, syscall.SIGTERM)
			r.wantExit(t, 0, 8*time.Second)
		})
	})
}

// halfRequest manda um cadastro sem o último byte do corpo. Com ele, a resposta é 422: o nome é um número.
func (w *world) halfRequest(t *testing.T, addr string) net.Conn {
	t.Helper()
	c, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	body := `{"email":"ana@example.com","display_name":1,"password":"uma senha bem longa"`
	if _, err := fmt.Fprintf(c, "POST /v1/users HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s", len(body)+1, body); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond) // o servidor precisa ter lido os cabeçalhos
	return c
}

var keyLine = regexp.MustCompile(`\b[A-Z2-7]{32}\b`)

// say responde às perguntas do comando.
func (r *running) say(t *testing.T, lines ...string) {
	t.Helper()
	if _, err := io.WriteString(r.in, strings.Join(lines, "\n")+"\n"); err != nil {
		t.Fatal(err)
	}
}

// device é um aplicativo autenticador com a chave que o comando mostrou.
func (r *running) device(t *testing.T) *device {
	t.Helper()
	eventually(t, 20*time.Second, "key on the screen", func() bool { return keyLine.MatchString(r.out.text()) })
	return newDevice(t, keyLine.FindString(r.out.text()))
}

// createAdmin cria o administrador pela CLI, como uma pessoa.
func (w *world) createAdmin(t *testing.T, email, name, password string) (*running, *device) {
	t.Helper()
	r := w.start(t, w.secrets(t, "core migrate"), "core admin create")
	r.say(t, email, name, password, password)
	d := r.device(t)
	r.say(t, d.code(t))
	r.wantExit(t, 0, 20*time.Second)
	return r, d
}

// device é o aplicativo autenticador de uma pessoa.
type device struct {
	secret []byte
	last   int64 // o intervalo do último código, que não vale de novo
}

func newDevice(t *testing.T, secret string) *device {
	t.Helper()
	raw, err := base32.StdEncoding.DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	return &device{secret: raw}
}

// code dá um código ainda não usado. São aceitos o do intervalo atual, o anterior e o seguinte: começar pelo anterior dá
// três seguidos sem esperar. No fim do intervalo, espera o próximo, para o código não vencer no caminho.
func (d *device) code(t *testing.T) string {
	t.Helper()
	eventually(t, 40*time.Second, "next code", func() bool {
		now := time.Now().Unix()
		next := max(d.last+1, now/30-1)
		if next > now/30+1 || now%30 > 27 {
			return false
		}
		d.last = next
		return true
	})
	return totp.Code(d.secret, d.last)
}

func testAdmin(t *testing.T, w *world, owner *pgx.Conn) {
	const email, password = "ana@example.com", "uma senha bem longa" //nolint:gosec // só existe no teste
	secrets := w.secrets(t, "core migrate")
	active := func() int {
		return count(t, owner, "SELECT count(*) FROM users WHERE email = $1 AND role = 'admin' AND disabled_at IS NULL", email)
	}

	r, _ := w.createAdmin(t, email, "Ana", password)
	if active() != 1 || strings.Contains(r.out.text()+r.errOut.text(), password) {
		t.Errorf("%d administrators, want 1, and no password on the screen", active())
	}

	r = w.start(t, secrets, "core admin reset")
	r.say(t, email)
	r.say(t, r.device(t).code(t))
	r.wantExit(t, 0, 20*time.Second)
	if n := count(t, owner, "SELECT count(*) FROM outbox_events WHERE data->>'action' = 'admin_reset'"); n != 1 {
		t.Errorf("%d admin_reset events, want 1", n)
	}

	r = w.start(t, secrets, "core admin reset")
	r.say(t, "nobody@example.com")
	r.wantExit(t, 1, 20*time.Second)
	if text := r.errOut.text(); !strings.Contains(text, "não há administrador") || strings.Contains(text+r.out.text(), `"level"`) {
		t.Errorf("the error belongs on the screen, not in the log: %q", text)
	}

	r = w.start(t, secrets, "core admin create")
	eventually(t, 20*time.Second, "question", func() bool { return strings.Contains(r.out.text(), "E-mail") })
	r.signal(t, syscall.SIGINT)
	select {
	case <-r.exited:
	case <-time.After(5 * time.Second):
		t.Error("Ctrl+C does not stop a command that waits for typing")
	}

	r = w.start(t, secrets, "core admin remove")
	r.say(t, email)
	r.wantExit(t, 0, 20*time.Second)
	if active() != 0 {
		t.Error("still active")
	}
}

var run = map[string]func(context.Context, []string, io.Reader, io.Writer, io.Writer) int{
	"core": core.Run, "provider": provider.Run, "audit": audit.Run, "risk": risk.Run,
}

func TestUsage(t *testing.T) {
	for service, wrong := range map[string][]string{
		"core":     {"", "core", "core serve", "core api now", "core reset-reader", "core reset-reader a b", "core admin add", "core admin create x", "core -h", "risk serve", "api"},
		"provider": {"", "provider", "provider migrate", "provider serve x", "core api"},
		"audit":    {"", "audit", "audit api", "audit migrate x"},
		"risk":     {"", "risk", "risk migrate", "risk serve x"},
	} {
		for _, command := range wrong {
			var out, errOut bytes.Buffer
			if code := run[service](t.Context(), strings.Fields(command), strings.NewReader(""), &out, &errOut); code != 2 ||
				!strings.Contains(errOut.String(), "uso: flowbank "+service) || out.Len() > 0 {
				t.Errorf("%s: %q gives %d, %q, %q; want 2 and the usage", service, command, code, &out, &errOut)
			}
		}
	}
}
