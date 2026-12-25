package reporting_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"flowbank/core/internal/appapi"
	"flowbank/core/internal/reporting"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/testkit"
)

// counter conta os comandos de dados que o tratador manda ao banco: a escolha dos ids e as cargas de transactionview.
type counter struct{ ids, loads int }

func (c *counter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	switch {
	case strings.Contains(q.SQL, "WITH ORDINALITY"):
		c.loads++
	case strings.Contains(q.SQL, "FROM transactions"):
		c.ids++
	}
	return ctx
}

func (*counter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// Quem manda rejeitadas para a Ana não aumenta o número de consultas dela nem encurta as páginas.
func TestRejectedByOthersCostNoExtraQueries(t *testing.T) {
	pg := testkit.Postgres(t, "core")
	api := pg.Pool(t, db.Config{Database: "flowbank", Role: "core_api"})
	config, count := api.Config(), &counter{}
	config.ConnConfig.Tracer = count
	traced, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(traced.Close)
	s := scene{pg: pg, api: api}.with(t)
	if s.h, err = reporting.NewAppHandler(traced); err != nil {
		t.Fatal(err)
	}

	// Do mais antigo para o mais novo: o que a Ana vê e, por cima, milhares que ela não vê.
	funding, _ := s.list(t, s.ana, appapi.ListTransactionsParams{})
	ownRejected := []uuid.UUID{s.reject(t, s.a1, s.a2), s.reject(t, s.a1, s.b), s.reject(t, s.a1, s.a2)}
	sent := []uuid.UUID{s.send(t, s.a1, s.a2, 1), s.send(t, s.a1, s.b, 1), s.send(t, s.a1, s.a2, 1)}
	if _, err := pg.Owner.Exec(t.Context(), `
		INSERT INTO transactions (type, status, rejection_code, source_account_id, destination_account_id, amount_cents,
		                          initiated_by, idempotency_key, request_hash, trace_id)
		SELECT 'transfer', 'rejected', 'insufficient_funds', $1, $2, 1, $3, gen_random_uuid(), sha256(''), $4
		  FROM generate_series(1, 3000)`, s.b, s.a1, s.bia.ID, traceID); err != nil {
		t.Fatal(err)
	}

	newestFirst := func(ids ...uuid.UUID) []uuid.UUID { slices.Reverse(ids); return ids }
	all := newestFirst(slices.Concat(funding, ownRejected, sent)...)
	for name, tc := range map[string]struct {
		p    appapi.ListTransactionsParams
		want []uuid.UUID
	}{
		"no filter":         {appapi.ListTransactionsParams{}, all},
		"type":              {appapi.ListTransactionsParams{Type: new(appapi.TransactionType("transfer"))}, all[:6]},
		"rejected":          {appapi.ListTransactionsParams{Status: new(appapi.TransactionStatus("rejected"))}, all[3:6]},
		"receiving wallet":  {appapi.ListTransactionsParams{WalletId: &s.a1}, all},
		"own destination":   {appapi.ListTransactionsParams{WalletId: &s.a2}, []uuid.UUID{sent[2], sent[0], ownRejected[2], ownRejected[0]}},
		"wallet and status": {appapi.ListTransactionsParams{WalletId: &s.a1, Status: new(appapi.TransactionStatus("completed"))}, slices.Concat(all[:3], funding)},
	} {
		tc.p.Limit = new(2)
		var seen []uuid.UUID
		for {
			*count = counter{}
			ids, next := s.list(t, s.ana, tc.p)
			if count.ids != 1 || count.loads != 1 {
				t.Errorf("%s: %d id queries and %d loads for one page", name, count.ids, count.loads)
			}
			seen = append(seen, ids...)
			if next == nil {
				break
			}
			if len(ids) != 2 || *next != ids[1].String() || len(seen) > len(tc.want) {
				t.Fatalf("%s: page %v, next %v", name, ids, *next)
			}
			tc.p.Cursor = next
		}
		if !slices.Equal(seen, tc.want) {
			t.Errorf("%s: got %v, want %v", name, seen, tc.want)
		}
	}
}
