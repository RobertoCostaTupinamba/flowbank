package pgtest

import (
	"bytes"
	"crypto/rand"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/exec"
	"github.com/testcontainers/testcontainers-go/wait"
)

// Os dois bancos de deploy/. broken é o papel cujo segredo os testes estragam; não é o primeiro a ser criado.
var databases = []struct {
	name, script, database, broken string
	roles                          []string
}{
	{"core", "../../deploy/postgres-core/init.sh", "flowbank", "core_admin",
		[]string{"core_owner", "core_api", "core_admin", "core_worker", "core_auditor"}},
	{"audit", "../../deploy/postgres-audit/init.sh", "audit", "audit_app",
		[]string{"audit_owner", "audit_app"}},
}

func logs(t *testing.T, c testcontainers.Container) string {
	t.Helper()
	r, err := c.Logs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Um banco que não terminou de ser criado não pode subir, nem quando o container é reiniciado.
func TestFailedInitNeverBecomesReady(t *testing.T) {
	password := func(role string) testcontainers.ContainerFile { return secret(role, rand.Text(), 0o444) }
	for _, db := range databases {
		for _, tc := range []struct {
			name   string
			only   string                        // o banco em que o caso existe; vazio: os dois
			secret *testcontainers.ContainerFile // no lugar do segredo de db.broken; nil: ausente
			extra  []testcontainers.ContainerFile
			reason string
		}{
			{name: "missing secret", reason: "db_" + db.broken},
			{name: "unreadable secret", secret: new(secret(db.broken, rand.Text(), 0o400)), reason: "db_" + db.broken},
			{name: "newline-only secret", secret: new(secret(db.broken, "\n", 0o444)), reason: "db_" + db.broken},
			// O papel já existe quando o init.sh chega a ele, depois de ter criado o primeiro.
			{name: "failure after the first role", secret: new(password(db.broken)), reason: "already exists",
				extra: []testcontainers.ContainerFile{{Reader: strings.NewReader("CREATE ROLE " + db.broken),
					ContainerFilePath: "/docker-entrypoint-initdb.d/00.sql", FileMode: 0o444}}},
			// O banco e os papéis já existem quando as permissões das travas falham: falta uma das funções.
			{name: "failure in the last step", only: "core", secret: new(password(db.broken)), reason: "pg_try_advisory_lock(integer, integer) does not exist",
				extra: []testcontainers.ContainerFile{{Reader: strings.NewReader(`\connect template1
					SET allow_system_table_mods = on;
					ALTER FUNCTION pg_try_advisory_lock(integer, integer) RENAME TO gone;`),
					ContainerFilePath: "/docker-entrypoint-initdb.d/00.sql", FileMode: 0o444}}},
		} {
			if tc.only != "" && tc.only != db.name {
				continue
			}
			t.Run(db.name+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				files := append(tc.extra, password("postgres"))
				for _, role := range db.roles {
					if role != db.broken {
						files = append(files, password(role))
					} else if tc.secret != nil {
						files = append(files, *tc.secret)
					}
				}
				c, err := run(t, db.script, files, testcontainers.WithWaitStrategy(wait.ForExit().WithExitTimeout(30*time.Second)))
				for start := 1; start <= 2; start++ {
					if start == 2 {
						err = c.Start(t.Context())
					}
					if err != nil {
						t.Fatalf("start %d: still running: %v\n%s", start, err, logs(t, c))
					}
					state, err := c.State(t.Context())
					if err != nil || state.ExitCode == 0 {
						t.Fatalf("start %d: exit %d, %v; want a failure", start, state.ExitCode, err)
					}
				}
				out := logs(t, c)
				for _, want := range []string{tc.reason, "apague o volume"} {
					if !strings.Contains(out, want) {
						t.Errorf("log does not say %q:\n%s", want, out)
					}
				}
			})
		}
	}
}

func TestInitOnReadyDatabaseIsHarmless(t *testing.T) {
	for _, db := range databases {
		t.Run(db.name, func(t *testing.T) {
			t.Parallel()
			s := Start(t, db.script, db.database, db.roles...)
			code, out, err := s.container.Exec(t.Context(), []string{"/docker-entrypoint-initdb.d/init.sh"},
				exec.WithUser("postgres"), exec.WithEnv([]string{"POSTGRES_USER=postgres"}), exec.Multiplexed())
			if err != nil {
				t.Fatal(err)
			}
			message, _ := io.ReadAll(out)
			if code == 0 || !bytes.Contains(message, []byte(db.roles[0])) {
				t.Fatalf("exit %d: %s; want a refusal naming %s", code, message, db.roles[0])
			}
			if err := s.container.Stop(t.Context(), nil); err != nil {
				t.Fatal(err)
			}
			if err := s.container.Start(t.Context()); err != nil {
				t.Fatalf("database did not come back: %v\n%s", err, logs(t, s.container))
			}
			// O log guarda os dois avisos da criação, e a porta abre antes de o banco aceitar conexões: a espera de Start já se
			// dá por satisfeita. Só o terceiro aviso é o deste início.
			if err := wait.ForLog("database system is ready to accept connections").WithOccurrence(3).WaitUntilReady(t.Context(), s.container); err != nil {
				t.Fatal(err)
			}
			if s.addr, err = s.container.PortEndpoint(t.Context(), "5432/tcp", ""); err != nil {
				t.Fatal(err)
			}
			s.Connect(t, db.roles[0])
		})
	}
}

func TestInitDoesNotLogPasswords(t *testing.T) {
	for _, db := range databases {
		t.Run(db.name, func(t *testing.T) {
			t.Parallel()
			passwords := []string{rand.Text()}
			files := []testcontainers.ContainerFile{secret("postgres", passwords[0], 0o444)}
			for _, role := range db.roles {
				passwords = append(passwords, rand.Text())
				files = append(files, secret(role, passwords[len(passwords)-1], 0o444))
			}
			c, err := run(t, db.script, files,
				testcontainers.WithCmd("postgres", "-c", "log_statement=all", "-c", "log_min_duration_statement=0"),
				testcontainers.WithWaitStrategyAndDeadline(2*time.Minute,
					wait.ForLog("database system is ready to accept connections").WithOccurrence(2)))
			if err != nil {
				t.Fatal(err)
			}
			out := logs(t, c)
			if !strings.Contains(out, "CREATE DATABASE") {
				t.Fatal("statement logging was not on")
			}
			// A do superusuário fica de fora: quem a define é a imagem, não o init.sh.
			for i, role := range db.roles {
				if strings.Contains(out, passwords[i+1]) {
					t.Errorf("password of %s is in the log", role)
				}
			}
		})
	}
}
