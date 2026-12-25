package testkit_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"flowbank/pkg/platform/db"
	"flowbank/pkg/testkit"
)

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != code {
		t.Errorf("got %v, want SQLSTATE %s", err, code)
	}
}

func scan[T any](t *testing.T, pg *testkit.PG, sql string, args ...any) (value T) {
	t.Helper()
	if err := pg.Owner.QueryRow(t.Context(), sql, args...).Scan(&value); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return value
}

func TestPostgresHasSchemaAndRealRoles(t *testing.T) {
	for service, tc := range map[string]struct{ role, table, forbidden string }{
		"core":  {"core_api", "transactions", "UPDATE accounts SET balance_cents = 1"},
		"audit": {"audit_app", "journal", "UPDATE journal SET body = ''"},
	} {
		t.Run(service, func(t *testing.T) {
			pg := testkit.Postgres(t, service)
			pool := pg.Pool(t, db.Config{Role: tc.role, MaxConns: 3})
			if got := pool.Config().MaxConns; got != 3 {
				t.Errorf("MaxConns = %d, want 3", got)
			}
			var role, limit string
			if err := pool.QueryRow(t.Context(), "SELECT session_user, current_setting('statement_timeout')").Scan(&role, &limit); err != nil {
				t.Fatal(err)
			}
			if role != tc.role || limit != "3s" {
				t.Errorf("connected as %s with statement_timeout %s, want %s and 3s", role, limit, tc.role)
			}
			if _, err := pool.Exec(t.Context(), "SELECT * FROM "+tc.table); err != nil {
				t.Error(err)
			}
			_, err := pool.Exec(t.Context(), tc.forbidden)
			wantCode(t, err, "42501")
			if got := scan[string](t, pg, "SELECT session_user::text"); got != service+"_owner" {
				t.Errorf("Owner is %s", got)
			}
		})
	}
}

// customer grava uma pessoa com duas carteiras direto no banco; coretest, que faz isto melhor, é só do core.
func customer(t *testing.T, pg *testkit.PG, email string) (user string, wallets [2]string) {
	t.Helper()
	user = scan[string](t, pg, "INSERT INTO users (email, display_name, password_hash) VALUES ($1, 'x', '!') RETURNING id::text", email)
	for i := range wallets {
		wallets[i] = scan[string](t, pg, "INSERT INTO accounts (user_id, name) VALUES ($1, 'x') RETURNING id::text", user)
	}
	return user, wallets
}

// O limite de depósitos usa business_day: o mesmo caminho do limite de transferências, sem precisar de saldo.
const deposit = `INSERT INTO deposits (user_id, wallet_id, amount_cents, idempotency_key, request_hash, trace_id)
	VALUES ($1, $2, 1000000, gen_random_uuid(), sha256(''), repeat('a', 32)) RETURNING business_day`

func TestMidnightArrivesInSeconds(t *testing.T) {
	const until = 6 * time.Second
	pg := testkit.PostgresNearMidnight(t, "core", until)
	user, wallets := customer(t, pg, "ana@example.com")
	api := pg.Pool(t, db.Config{Role: "core_api"})
	if left := time.Until(pg.Midnight); left > until {
		t.Errorf("midnight in %v, want at most %v", left, until)
	}

	time.Sleep(time.Until(pg.Midnight) - time.Second)
	var before, during, after time.Time
	tx, err := api.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if err := tx.QueryRow(t.Context(), "SELECT now()").Scan(&before); err != nil {
		t.Fatal(err)
	}
	if !before.Before(pg.Midnight) {
		t.Fatalf("the machine is too slow: the transaction began at %v, after midnight, %v", before, pg.Midnight)
	}
	// Dentro da mesma transação, o dia não muda, mesmo depois da meia-noite.
	if _, err := tx.Exec(t.Context(), "SELECT pg_sleep(1.5)"); err != nil {
		t.Fatal(err)
	}
	var clock time.Time
	if err := tx.QueryRow(t.Context(), "SELECT clock_timestamp()").Scan(&clock); err != nil || !clock.After(pg.Midnight) {
		t.Fatalf("clock %v, %v; want it after %v", clock, err, pg.Midnight)
	}
	if err := tx.QueryRow(t.Context(), deposit, user, wallets[0]).Scan(&during); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	// O teto do dia anterior acabou; só o dia novo deixa este passar.
	if err := api.QueryRow(t.Context(), deposit, user, wallets[1]).Scan(&after); err != nil {
		t.Fatalf("after midnight: %v", err)
	}
	if got := after.Sub(during); got != 24*time.Hour {
		t.Errorf("business days %v and %v, want consecutive", during, after)
	}
	_, err = api.Exec(t.Context(), deposit, user, wallets[1])
	wantCode(t, err, "FB001")
}

// TestSwallowCommitChild termina em falha de propósito; só roda dentro de TestSwallowCommitGivesUp.
func TestSwallowCommitChild(t *testing.T) {
	if os.Getenv("TESTKIT_ENDING") != "swallow" {
		t.Skip("roda em outro processo, por TestSwallowCommitGivesUp")
	}
	pg := testkit.Postgres(t, "core")
	proxy := testkit.Proxy(t, pg.Addr())
	tx, err := pg.Owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(t.Context(), "UPDATE users SET browser_epoch = 1"); err != nil {
		t.Fatal(err)
	}
	pg.SwallowCommit(t, proxy, "users")
}

// Uma escrita esquecida aberta na tabela tem de aparecer como erro, e não prender o teste.
func TestSwallowCommitGivesUp(t *testing.T) {
	out, err := child(t, "TestSwallowCommitChild", "30s", "TESTKIT_ENDING=swallow")
	if err == nil || !strings.Contains(out, "SQLSTATE 55P03") {
		t.Errorf("ended with %v, want a lock timeout\n%s", err, out)
	}
}

// Regra 10: a transação é gravada e quem pediu não fica sabendo, sem que o código testado ajude.
func TestSwallowCommit(t *testing.T) {
	pg := testkit.Postgres(t, "core")
	// Só o dono pode usar travas consultivas: o papel do produto que grava não precisa delas para o COMMIT ser segurado.
	_, err := pg.Connect(t, "postgres").Exec(t.Context(), `DO $$ DECLARE f regprocedure; BEGIN
		FOR f IN SELECT oid FROM pg_proc WHERE proname ~ '^pg_(try_)?advisory_' LOOP
			EXECUTE format('REVOKE EXECUTE ON FUNCTION %s FROM PUBLIC', f);
			EXECUTE format('GRANT EXECUTE ON FUNCTION %s TO core_owner', f);
		END LOOP; END $$`)
	if err != nil {
		t.Fatal(err)
	}
	user, wallets := customer(t, pg, "ana@example.com")
	proxy := testkit.Proxy(t, pg.Addr())
	api := pg.Pool(t, db.Config{Role: "core_api", Host: proxy.Addr()})
	count := func() int { return scan[int](t, pg, "SELECT count(*) FROM deposits") }

	calls := 0
	request := func() error {
		return db.InTx(t.Context(), api, func(tx pgx.Tx) error {
			calls++
			_, err := tx.Exec(t.Context(), `INSERT INTO deposits (user_id, wallet_id, amount_cents, idempotency_key, request_hash, trace_id)
				VALUES ($1, $2, 1, gen_random_uuid(), sha256(''), repeat('a', 32))`, user, wallets[0])
			return err
		})
	}
	swallowed := pg.SwallowCommit(t, proxy, "deposits")
	if err := request(); !errors.Is(err, db.ErrUnavailable) {
		t.Errorf("got %v, want ErrUnavailable", err)
	}
	select {
	case <-swallowed:
	default:
		t.Error("nothing was swallowed")
	}
	if calls != 1 || count() != 1 {
		t.Errorf("%d calls and %d rows, want 1 and 1", calls, count())
	}
	// Só o primeiro se perde.
	if err := request(); err != nil || count() != 2 {
		t.Errorf("next commit: %v, %d rows; want success and 2", err, count())
	}
}
