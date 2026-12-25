package db

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"flowbank/internal/pgtest"
	"flowbank/internal/pki"
)

func open(t *testing.T, c Config) *pgxpool.Pool {
	t.Helper()
	p, err := Open(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

func exec(t *testing.T, c *pgx.Conn, sql string) {
	t.Helper()
	if _, err := c.Exec(t.Context(), sql); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func show(t *testing.T, p *pgxpool.Pool, query string) (value string) {
	t.Helper()
	if err := p.QueryRow(t.Context(), query).Scan(&value); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return value
}

// raise faz o servidor responder com o SQLSTATE pedido.
func raise(ctx context.Context, tx pgx.Tx, code string) error {
	_, err := tx.Exec(ctx, "DO $$ BEGIN RAISE EXCEPTION 'provoked' USING ERRCODE = '"+code+"'; END $$")
	return err
}

func between(t *testing.T, got, low, high time.Duration) {
	t.Helper()
	if got < low || got > high {
		t.Errorf("took %v, want between %v and %v", got, low, high)
	}
}

func TestDB(t *testing.T) {
	server := pgtest.Start(t, "../../../deploy/postgres-core/init.sh", "flowbank",
		"core_owner", "core_api", "core_admin", "core_worker", "core_auditor")
	server.Secrets(t)
	admin := server.Connect(t, "postgres")
	owner := server.Connect(t, "core_owner")
	exec(t, owner, "CREATE TABLE marks (id int PRIMARY KEY)")
	exec(t, owner, "GRANT SELECT, INSERT ON marks TO core_api")
	marks := func(t *testing.T) (n int) {
		t.Helper()
		if err := owner.QueryRow(t.Context(), "SELECT count(*) FROM marks").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	config := Config{Host: server.Addr(), Database: "flowbank", Role: "core_api", MaxConns: 1}

	t.Run("session settings", func(t *testing.T) {
		p := open(t, config)
		for query, want := range map[string]string{
			"SHOW idle_in_transaction_session_timeout":                       "2s",
			"SHOW statement_timeout":                                         "3s",
			"SELECT current_user::text":                                      "core_api",
			"SELECT ssl::text FROM pg_stat_ssl WHERE pid = pg_backend_pid()": "true",
			"SELECT version FROM pg_stat_ssl WHERE pid = pg_backend_pid()":   "TLSv1.3",
			"SELECT current_database()::text":                                "flowbank",
		} {
			if got := show(t, p, query); got != want {
				t.Errorf("%s = %q, want %q", query, got, want)
			}
		}
		if got := p.Config().MaxConns; got != 1 {
			t.Errorf("MaxConns = %d, want 1", got)
		}
		long := config
		long.StatementTimeout = 5 * time.Minute
		if got := show(t, open(t, long), "SHOW statement_timeout"); got != "5min" {
			t.Errorf("statement_timeout = %q, want 5min", got)
		}
		// Para o PostgreSQL, 0 ms é não ter limite.
		for _, limit := range []time.Duration{500 * time.Microsecond, -time.Second} {
			c := config
			c.StatementTimeout = limit
			if p, err := Open(t.Context(), c); err == nil {
				p.Close()
				t.Errorf("opened with a statement timeout of %v", limit)
			}
		}
	})

	// O banco e o pgx repetem na mensagem o valor que recusaram.
	t.Run("traces have no values", func(t *testing.T) {
		exporter, provider := tracetest.NewInMemoryExporter(), otel.GetTracerProvider()
		otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter)))
		t.Cleanup(func() { otel.SetTracerProvider(provider) })
		p := open(t, config)
		const email = "ana@example.com"
		ctx, span := otel.Tracer("test").Start(t.Context(), "operation") // fora de um trace, nada é gravado
		defer span.End()
		exec := func(sql string, args ...any) error { _, err := p.Exec(ctx, sql, args...); return err }
		for name, tc := range map[string]struct {
			run  func() error
			want string // texto que continua no trace
		}{
			"refused by the server": {func() error { return exec("SELECT $1::uuid", email) }, ""},
			"refused by pgx":        {func() error { return exec("SELECT $1::int4", struct{ Email string }{email}) }, ""},
			"refused while reading": {func() error {
				var n int
				return p.QueryRow(ctx, "SELECT $1::text", email).Scan(&n)
			}, ""},
			"refused by pgx in a COPY": {func() error { // o servidor o devolve como 57014
				_, err := p.CopyFrom(ctx, pgx.Identifier{"marks"}, []string{"id"}, pgx.CopyFromRows([][]any{{email}}))
				return err
			}, ""},
			"refused by pgx in the simple protocol": {func() error {
				return exec("SELECT $1", pgx.QueryExecModeSimpleProtocol, struct{ Email string }{email})
			}, ""},
			"unique violation": {func() error {
				return errors.Join(exec("CREATE TEMP TABLE people (email text UNIQUE)"),
					exec("INSERT INTO people VALUES ($1)", email), exec("INSERT INTO people VALUES ($1)", email))
			}, "23505"},
		} {
			exporter.Reset()
			if err := tc.run(); err == nil {
				t.Errorf("%s: no error", name)
			}
			spans := fmt.Sprintf("%+v", exporter.GetSpans())
			if len(exporter.GetSpans()) == 0 || !strings.Contains(spans, tc.want) {
				t.Errorf("%s: spans without %q: %s", name, tc.want, spans)
			}
			if strings.Contains(spans, email) {
				t.Errorf("%s: the value is in the trace", name)
			}
		}
	})

	t.Run("wrong role", func(t *testing.T) {
		exec(t, admin, "GRANT core_worker TO core_auditor")
		exec(t, admin, "ALTER ROLE core_auditor SET role = core_worker")
		c := config
		c.Role = "core_auditor"
		start := time.Now()
		p, err := Open(t.Context(), c)
		if p != nil || !errors.Is(err, ErrWrongRole) {
			t.Fatalf("got %v, %v; want ErrWrongRole", p, err)
		}
		between(t, time.Since(start), 0, 20*time.Second)
	})

	// Senha trocada, segredo ausente e certificado de outra CA não se resolvem esperando.
	t.Run("refused at once", func(t *testing.T) {
		wrong, stranger := rand.Text(), t.TempDir()
		ca, err := pki.NewCA()
		if err != nil {
			t.Fatal(err)
		}
		dir := server.Secrets(t)
		password, err := os.ReadFile(filepath.Join(dir, "db_core_api"))
		if err != nil {
			t.Fatal(err)
		}
		for name, content := range map[string][]byte{"ca.crt": ca.CertPEM, "db_core_api": password} {
			if err := os.WriteFile(filepath.Join(stranger, name), content, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, "db_core_api"), []byte(wrong), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(dir, "db_core_admin")); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct{ name, dir, role, want string }{
			{"wrong password", dir, "core_api", "28P01"},
			{"missing secret", dir, "core_admin", "db_core_admin"},
			{"another CA", stranger, "core_api", "certificate"},
		} {
			t.Setenv("SECRETS_DIR", tc.dir)
			c := config
			c.Role = tc.role
			start := time.Now()
			_, err := Open(t.Context(), c)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%s: %v; want an error with %q", tc.name, err, tc.want)
				continue
			}
			if strings.Contains(err.Error(), wrong) || strings.Contains(err.Error(), string(password)) {
				t.Errorf("%s: the error has the password", tc.name)
			}
			between(t, time.Since(start), 0, 20*time.Second)
		}
	})

	t.Run("no free connection", func(t *testing.T) {
		p := open(t, config)
		held, err := Acquire2s(t.Context(), p)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if c, err := Acquire2s(t.Context(), p); c != nil || !errors.Is(err, ErrUnavailable) {
			t.Fatalf("got %v, %v; want ErrUnavailable", c, err)
		}
		between(t, time.Since(start), 1900*time.Millisecond, 7*time.Second)

		called := false
		if err := InTx(t.Context(), p, func(pgx.Tx) error { called = true; return nil }); !errors.Is(err, ErrUnavailable) || called {
			t.Fatalf("InTx: %v, called %v; want ErrUnavailable without calling", err, called)
		}

		gone, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := Acquire2s(gone, p); !errors.Is(err, context.Canceled) || errors.Is(err, ErrUnavailable) {
			t.Errorf("cancelled by the caller: %v; want only context.Canceled", err)
		}
		held.Release()
		again, err := Acquire2s(t.Context(), p)
		if err != nil {
			t.Fatal(err)
		}
		again.Release()
	})

	t.Run("transactions", func(t *testing.T) {
		p := open(t, config)
		ctx := t.Context()
		business := errors.New("not enough money")
		next := 0
		for _, tc := range []struct {
			name      string
			code      string
			failures  int // quantas tentativas falham antes de dar certo
			retryOn   []string
			wantCalls int
			wantErr   error
			wantCode  string
		}{
			{name: "success", wantCalls: 1},
			{name: "deadlock, then success", code: "40P01", failures: 2, wantCalls: 3},
			{name: "serialization, then success", code: "40001", failures: 1, wantCalls: 2},
			{name: "deadlock three times", code: "40P01", failures: 9, wantCalls: 3, wantErr: ErrUnavailable},
			{name: "FB001 not asked", code: "FB001", failures: 1, wantCalls: 1, wantCode: "FB001"},
			{name: "FB001 asked", code: "FB001", failures: 2, retryOn: []string{"FB001"}, wantCalls: 3},
			{name: "FB001 asked, three times", code: "FB001", failures: 9, retryOn: []string{"FB001"}, wantCalls: 3, wantErr: ErrUnavailable},
			{name: "database error", code: "23505", failures: 1, wantCalls: 1, wantCode: "23505"},
			{name: "business error", failures: 1, wantCalls: 1, wantErr: business},
			{name: "statement timeout", code: "57014", failures: 1, wantCalls: 1, wantErr: ErrUnavailable},
		} {
			t.Run(tc.name, func(t *testing.T) {
				before, calls := marks(t), 0
				next++
				err := InTx(ctx, p, func(tx pgx.Tx) error {
					calls++
					if _, err := tx.Exec(ctx, "INSERT INTO marks VALUES ($1)", next); err != nil {
						return err
					}
					if calls > tc.failures {
						return nil
					}
					if tc.code == "" {
						return business
					}
					return raise(ctx, tx, tc.code)
				}, tc.retryOn...)
				if calls != tc.wantCalls {
					t.Errorf("%d calls, want %d", calls, tc.wantCalls)
				}
				written := 0
				var pg *pgconn.PgError
				switch {
				case tc.wantErr != nil:
					if !errors.Is(err, tc.wantErr) {
						t.Errorf("got %v, want %v", err, tc.wantErr)
					}
				case tc.wantCode != "":
					if !errors.As(err, &pg) || pg.Code != tc.wantCode || errors.Is(err, ErrUnavailable) {
						t.Errorf("got %v, want SQLSTATE %s as it came", err, tc.wantCode)
					}
				case err != nil:
					t.Error(err)
				default:
					written = 1
				}
				if got := marks(t) - before; got != written {
					t.Errorf("%d rows written, want %d", got, written)
				}
			})
		}
	})

	// A função termina bem e é o COMMIT que falha: tudo tem de ser refeito, uma vez só no banco.
	t.Run("failure at commit", func(t *testing.T) {
		exec(t, owner, `CREATE SEQUENCE commits; GRANT USAGE ON commits TO core_api;
			CREATE FUNCTION fail_first() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
				IF nextval('commits') = 1 THEN RAISE EXCEPTION 'provoked' USING ERRCODE = '40001'; END IF;
				RETURN NULL; END $$;
			CREATE CONSTRAINT TRIGGER at_commit AFTER INSERT ON marks DEFERRABLE INITIALLY DEFERRED
				FOR EACH ROW EXECUTE FUNCTION fail_first()`)
		p, before, calls := open(t, config), marks(t), 0
		err := InTx(t.Context(), p, func(tx pgx.Tx) error {
			calls++
			_, err := tx.Exec(t.Context(), "INSERT INTO marks VALUES (100)")
			return err
		})
		if err != nil || calls != 2 || marks(t) != before+1 {
			t.Fatalf("%v, %d calls, %d rows; want success, 2 and 1", err, calls, marks(t)-before)
		}
	})

	// O banco grava e a resposta se perde: refazer poderia gravar duas vezes.
	t.Run("answer of the commit lost", func(t *testing.T) {
		for i, tc := range []struct {
			name   string
			cancel bool // quem chamou desiste no mesmo instante
			want   error
		}{
			{"connection lost", false, ErrUnavailable},
			{"caller gave up", true, context.Canceled},
		} {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var committing atomic.Bool
			c := config
			c.Host = relay(t, server.Addr(), 0, func() (deliver bool) {
				lose := committing.CompareAndSwap(true, false) // só esta: uma nova tentativa teria caminho livre
				if lose && tc.cancel {
					cancel()
				}
				return !lose
			})
			p, before, calls := open(t, c), marks(t), 0
			err := InTx(ctx, p, func(tx pgx.Tx) error {
				calls++
				_, err := tx.Exec(ctx, "INSERT INTO marks VALUES ($1)", 400+i)
				committing.Store(true) // a próxima resposta é a do COMMIT
				return err
			})
			if !errors.Is(err, tc.want) || (tc.cancel && errors.Is(err, ErrUnavailable)) {
				t.Errorf("%s: got %v, want %v", tc.name, err, tc.want)
			}
			if calls != 1 || marks(t) != before+1 {
				t.Errorf("%s: %d calls and %d rows, want 1 and 1", tc.name, calls, marks(t)-before)
			}
		}
	})

	// Em todos, a única conexão do conjunto tem de voltar inteira para o próximo.
	t.Run("limits inside the transaction", func(t *testing.T) {
		p := open(t, config)
		sleep := func(ctx context.Context, tx pgx.Tx, s string) error {
			_, err := tx.Exec(ctx, "SELECT pg_sleep("+s+")")
			return err
		}
		insert := func(ctx context.Context, tx pgx.Tx) error {
			_, err := tx.Exec(ctx, "INSERT INTO marks VALUES (200)")
			return err
		}
		for _, tc := range []struct {
			name      string
			low, high time.Duration
			fn        func(ctx context.Context, cancel func(), tx pgx.Tx) error
			want      error
		}{
			{"one slow statement", 2900 * time.Millisecond, 7 * time.Second, func(ctx context.Context, _ func(), tx pgx.Tx) error {
				return errors.Join(insert(ctx, tx), sleep(ctx, tx, "20"))
			}, ErrUnavailable},
			// A função usa o contexto de quem chamou, que não tem prazo: quem corta é o InTx.
			{"many statements", 7900 * time.Millisecond, 12 * time.Second, func(ctx context.Context, _ func(), tx pgx.Tx) error {
				if err := insert(ctx, tx); err != nil {
					return err
				}
				for range 10 {
					if err := sleep(ctx, tx, "1.5"); err != nil {
						return err
					}
				}
				return nil
			}, ErrUnavailable},
			{"stopped in the middle", 2400 * time.Millisecond, 7 * time.Second, func(ctx context.Context, _ func(), tx pgx.Tx) error {
				if err := insert(ctx, tx); err != nil {
					return err
				}
				time.Sleep(2500 * time.Millisecond)
				return sleep(ctx, tx, "0")
			}, ErrUnavailable},
			{"connection lost", 0, 7 * time.Second, func(ctx context.Context, _ func(), tx pgx.Tx) error {
				if err := insert(ctx, tx); err != nil {
					return err
				}
				if _, err := admin.Exec(ctx, "SELECT pg_terminate_backend($1)", tx.Conn().PgConn().PID()); err != nil {
					return err
				}
				return sleep(ctx, tx, "0.5")
			}, ErrUnavailable},
			{"caller gave up", 0, 2900 * time.Millisecond, func(ctx context.Context, cancel func(), tx pgx.Tx) error {
				if err := insert(ctx, tx); err != nil {
					return err
				}
				time.AfterFunc(100*time.Millisecond, cancel)
				return sleep(ctx, tx, "20") // sem o cancelamento, pararia só aos 3 s
			}, context.Canceled},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				before, calls, start := marks(t), 0, time.Now()
				err := InTx(ctx, p, func(tx pgx.Tx) error { calls++; return tc.fn(ctx, cancel, tx) })
				between(t, time.Since(start), tc.low, tc.high)
				if !errors.Is(err, tc.want) || (tc.want != ErrUnavailable && errors.Is(err, ErrUnavailable)) { //nolint:errorlint // compara o caso, não o erro
					t.Errorf("got %v, want %v", err, tc.want)
				}
				if calls != 1 || marks(t) != before {
					t.Errorf("%d calls and %d rows, want 1 and 0", calls, marks(t)-before)
				}
				if err := InTx(t.Context(), p, func(tx pgx.Tx) error { return sleep(t.Context(), tx, "0") }); err != nil {
					t.Errorf("the pool did not recover: %v", err)
				}
			})
		}
	})

	t.Run("panic", func(t *testing.T) {
		p, before := open(t, config), marks(t)
		func() {
			defer func() {
				if recover() == nil {
					t.Error("the panic was swallowed")
				}
			}()
			_ = InTx(t.Context(), p, func(tx pgx.Tx) error {
				if _, err := tx.Exec(t.Context(), "INSERT INTO marks VALUES (300)"); err != nil {
					t.Error(err)
				}
				panic("provoked")
			})
		}()
		if err := InTx(t.Context(), p, func(pgx.Tx) error { return nil }); err != nil || marks(t) != before {
			t.Fatalf("after the panic: %v, %d rows", err, marks(t)-before)
		}
	})

	t.Run("database up 5 seconds later", func(t *testing.T) {
		late := relay(t, server.Addr(), 5*time.Second, nil)
		c := config
		c.Host = late
		start := time.Now()
		if got := show(t, open(t, c), "SELECT current_user::text"); got != "core_api" {
			t.Errorf("current_user = %q", got)
		}
		between(t, time.Since(start), 4900*time.Millisecond, 25*time.Second)
	})
}

// unused devolve um endereço em que ninguém escuta.
func unused(t *testing.T) (addr string) {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	_, port, err := net.SplitHostPort(l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return net.JoinHostPort("localhost", port)
}

// answers entrega o que o servidor manda enquanto deliver aceitar; depois, a cópia para e a conexão cai.
type answers struct {
	net.Conn
	deliver func() bool
}

func (a answers) Write(b []byte) (int, error) {
	if a.deliver != nil && !a.deliver() {
		return 0, io.ErrClosedPipe
	}
	return a.Conn.Write(b)
}

// relay devolve um endereço que recusa conexões e, depois de wait, passa a repassá-las a target. deliver, se
// houver, decide se cada resposta do servidor chega a quem conectou.
func relay(t *testing.T, target string, wait time.Duration, deliver func() bool) (addr string) {
	t.Helper()
	addr = unused(t)
	ctx := t.Context()
	time.AfterFunc(wait, func() {
		l, err := (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
		if err != nil {
			t.Error(err)
			return
		}
		context.AfterFunc(ctx, func() { _ = l.Close() })
		for {
			in, err := l.Accept()
			if err != nil {
				return
			}
			out, err := (&net.Dialer{}).DialContext(ctx, "tcp", target)
			if err != nil {
				_ = in.Close()
				continue
			}
			for _, pair := range [][2]net.Conn{{answers{in, deliver}, out}, {out, in}} {
				go func() {
					_, _ = io.Copy(pair[0], pair[1])
					_ = pair[0].Close()
				}()
			}
		}
	})
	return addr
}

func TestPermanentRefusals(t *testing.T) {
	for code, want := range map[string]bool{
		"57P01": false, "57P02": false, "57P03": false, // encerrando, caiu, subindo
		"53300": false, // conexões demais
		"28P01": true, "28000": true, "3D000": true, "42501": true,
	} {
		if got := permanent(fmt.Errorf("connect: %w", &pgconn.PgError{Code: code})); got != want {
			t.Errorf("permanent(%s) = %v, want %v", code, got, want)
		}
	}
}

func TestOpenGivesUpWithoutADatabase(t *testing.T) {
	ca, err := pki.NewCA()
	if err != nil {
		t.Fatal(err)
	}
	password, dir := rand.Text(), t.TempDir()
	t.Setenv("SECRETS_DIR", dir)
	for name, content := range map[string][]byte{"ca.crt": ca.CertPEM, "db_core_api": []byte(password)} {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	silent, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = silent.Close() }()

	var wg sync.WaitGroup
	defer wg.Wait()
	for name, host := range map[string]string{
		"nobody listening": unused(t),
		"no answer":        silent.Addr().String(), // aceita a conexão e se cala
	} {
		wg.Go(func() {
			start := time.Now()
			p, err := Open(t.Context(), Config{Host: host, Database: "flowbank", Role: "core_api", MaxConns: 1})
			between(t, time.Since(start), 29*time.Second, 31*time.Second)
			if p != nil || !errors.Is(err, ErrUnavailable) {
				t.Errorf("%s: %v, %v; want ErrUnavailable", name, p, err)
				return
			}
			if msg := err.Error(); strings.Contains(msg, password) || !strings.Contains(msg, host) || !strings.Contains(msg, "flowbank") {
				t.Errorf("%s: the error must name the database and the address, never the password: %s", name, strings.ReplaceAll(msg, password, "<password>"))
			}
		})
	}
	// Quem manda parar não espera os 30 s.
	wg.Go(func() {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		start := time.Now()
		if _, err := Open(ctx, Config{Host: silent.Addr().String(), Database: "flowbank", Role: "core_api"}); err == nil {
			t.Error("opened without a database")
		}
		between(t, time.Since(start), 0, 20*time.Second)
	})
}

func TestSafeText(t *testing.T) {
	const private = "ana@example.com"
	for text, want := range map[string]string{
		"bad value: " + private + " (SQLSTATE 22P02)":                           "o banco recusou um valor (SQLSTATE 22P02)",
		"cut: " + private + " (SQLSTATE 22":                                     "o banco recusou um valor (SQLSTATE 22)",
		"failed to encode args[0]: " + private:                                  "um parâmetro não pôde ser codificado para o banco",
		"COPY failed: unable to encode \"" + private + "\" (SQLSTATE 57014)":    "um parâmetro não pôde ser codificado para o banco",
		"duplicate key value violates unique constraint \"x\" (SQLSTATE 23505)": "duplicate key value violates unique constraint \"x\" (SQLSTATE 23505)",
	} {
		if got := SafeText(errors.New(text)); got != want {
			t.Errorf("%s: got %q, want %q", text, got, want)
		}
	}
}
