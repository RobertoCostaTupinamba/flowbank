package reporting

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"flowbank/core/internal/appapi"
	"flowbank/core/internal/session"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/testkit"
)

// 100 mil transações entre 500 carteiras, em 100 dias; a pessoa medida tem duas delas. Entram sem gatilhos, pelo
// superusuário, porque só o plano das consultas interessa.
const seed = `
	SET session_replication_role = replica;
	INSERT INTO users (id, email, display_name, password_hash)
	SELECT ('00000000-0000-0000-0001-' || lpad(n::text, 12, '0'))::uuid, n || '@example.com', 'P' || n, '!' FROM generate_series(0, 498) n;
	INSERT INTO accounts (id, user_id, name)
	SELECT ('00000000-0000-0000-0002-' || lpad(n::text, 12, '0'))::uuid,
	       ('00000000-0000-0000-0001-' || lpad(greatest(n - 1, 0)::text, 12, '0'))::uuid, 'C' FROM generate_series(0, 499) n;
	INSERT INTO transactions (id, type, status, source_account_id, destination_account_id, amount_cents, initiated_by, idempotency_key,
	                          request_hash, trace_id, business_day, created_at)
	SELECT uuidv7(-age), 'transfer', 'completed',
	       ('00000000-0000-0000-0002-' || lpad((n % 500)::text, 12, '0'))::uuid,
	       ('00000000-0000-0000-0002-' || lpad(((n + 1 + n / 500) % 500)::text, 12, '0'))::uuid, 1,
	       ('00000000-0000-0000-0001-' || lpad(greatest(n % 500 - 1, 0)::text, 12, '0'))::uuid, gen_random_uuid(), sha256(''), repeat('0', 32),
	       ((now() - age) AT TIME ZONE 'America/Sao_Paulo')::date, now() - age
	  FROM (SELECT n, (100000 - n) * interval '86.4 seconds' AS age FROM generate_series(1, 100000) n) x
	 WHERE n % 500 <> (n + 1 + n / 500) % 500;
	INSERT INTO ledger_entries (transaction_id, account_id, amount_cents, balance_after_cents)
	SELECT t.id, side.account, side.cents, 0 FROM transactions t,
	       LATERAL (VALUES (t.source_account_id, -t.amount_cents), (t.destination_account_id, t.amount_cents)) side (account, cents)
	 ORDER BY t.id;
	ANALYZE;`

func TestQueriesDoNotReadWholeTables(t *testing.T) {
	pg := testkit.Postgres(t, "core")
	root := pg.Connect(t, "postgres")
	if _, err := root.Exec(t.Context(), seed); err != nil {
		t.Fatal(err)
	}
	user := uuid.MustParse("00000000-0000-0000-0001-000000000000")
	wallet := uuid.MustParse("00000000-0000-0000-0002-000000000000")
	var middle, key uuid.UUID
	if err := root.QueryRow(t.Context(), `SELECT id, idempotency_key FROM transactions WHERE source_account_id = $1
		ORDER BY id DESC OFFSET 50 LIMIT 1`, wallet).Scan(&middle, &key); err != nil {
		t.Fatal(err)
	}

	for name, q := range map[string]struct {
		sql  string
		args []any
	}{
		"history":            {historyIDs, []any{user, nil, uuid.Max, nil, nil, 21}},
		"history, filtered":  {historyIDs, []any{user, wallet, middle, "transfer", "completed", 21}},
		"history by key":     {historyByKey, []any{user, nil, uuid.Max, nil, nil, 21, key}},
		"statement":          {statementLines, []any{wallet, user, uuid.Max, nil, nil, 21}},
		"statement, 2nd":     {statementLines, []any{wallet, user, middle, "2000-01-01", "2100-01-01", 21}},
		"dashboard, 30 days": {dashboardDays, []any{user}},
	} {
		rows, _ := root.Query(t.Context(), "EXPLAIN "+q.sql, q.args...) // CollectRows devolve o erro
		plan, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		text := strings.Join(plan, "\n")
		t.Logf("%s:\n%s", name, text)
		for _, table := range []string{"transactions", "ledger_entries"} {
			if strings.Contains(text, "Seq Scan on "+table) {
				t.Errorf("%s reads all of %s", name, table)
			}
		}
	}

	// Sem "Seq Scan" ainda dá para ler tudo, filtrando um índice inteiro: por isso contam-se as linhas lidas nas operações,
	// que incluem a consulta de transactionview. A pessoa tem cerca de 400 das 100 mil transações.
	read := func() (n int64) {
		if err := pg.Owner.QueryRow(context.Background(), `
			SELECT (SELECT sum(seq_tup_read) FROM pg_stat_user_tables WHERE relname IN ('transactions', 'ledger_entries'))::bigint
			     + (SELECT sum(idx_tup_read) FROM pg_stat_user_indexes WHERE relname IN ('transactions', 'ledger_entries'))::bigint`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	// Um backend só publica os contadores ao terminar: espera os do papel da api saírem.
	gone := `DO $$ BEGIN
		WHILE EXISTS (SELECT FROM pg_stat_activity WHERE usename = 'core_api') LOOP PERFORM pg_sleep(0.05); PERFORM pg_stat_clear_snapshot(); END LOOP;
	END $$`
	if _, err := root.Exec(t.Context(), "SELECT pg_stat_force_next_flush()"); err != nil {
		t.Fatal(err)
	}
	before := read()
	pool := pg.Pool(t, db.Config{Database: "flowbank", Role: "core_api"})
	h, ctx := AppHandler{pool}, session.NewContext(t.Context(), session.Session{UserID: user})
	_, err1 := h.ListTransactions(ctx, appapi.ListTransactionsRequestObject{})
	_, err2 := h.GetTransaction(ctx, appapi.GetTransactionRequestObject{TransactionId: middle})
	_, err3 := h.GetStatement(ctx, appapi.GetStatementRequestObject{WalletId: wallet})
	_, err4 := h.GetDashboard(ctx, appapi.GetDashboardRequestObject{})
	for _, err := range []error{err1, err2, err3, err4} {
		if err != nil {
			t.Fatal(err)
		}
	}
	pool.Close()
	if _, err := root.Exec(t.Context(), gone); err != nil {
		t.Fatal(err)
	}
	rows := read() - before
	t.Logf("rows read by the four operations: %d", rows)
	if rows == 0 || rows > 5000 {
		t.Errorf("the operations read %d rows, want only those of the person", rows)
	}
}
