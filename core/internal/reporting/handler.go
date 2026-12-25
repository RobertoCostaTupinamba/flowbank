// Package reporting atende histórico, extrato e dashboard.
package reporting

import (
	"context"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"flowbank/core/internal/appapi"
	"flowbank/core/internal/reporting/transactionview"
	"flowbank/core/internal/session"
	"flowbank/core/internal/web"
	"flowbank/pkg/platform/db"
)

// Ids do histórico: o que a pessoa vê do que saiu ou entrou nas carteiras dela. A condição de visibilidade vale antes
// dos limites, para que o escondido não ocupe lugar na página. Cada lado de cada carteira lê só o começo do seu índice.
// Em cada ramo a carteira é de $1, e basta o dono dela para a condição.
var historyIDs = `
	SELECT DISTINCT t.id
	  FROM accounts a CROSS JOIN LATERAL (
	       (SELECT t.id FROM transactions t
	         WHERE t.source_account_id = a.id AND t.id < $3
	           AND ($4::text IS NULL OR t.type = $4) AND ($5::text IS NULL OR t.status = $5)
	           AND ` + transactionview.Visible("$1", "a.user_id", "NULL") + `
	         ORDER BY t.id DESC LIMIT $6)
	       UNION ALL
	       (SELECT t.id FROM transactions t
	         WHERE t.destination_account_id = a.id AND t.id < $3
	           AND ($4::text IS NULL OR t.type = $4) AND ($5::text IS NULL OR t.status = $5)
	           AND ` + transactionview.Visible("$1", "NULL", "a.user_id") + `
	         ORDER BY t.id DESC LIMIT $6)) t
	 WHERE a.user_id = $1 AND ($2::uuid IS NULL OR a.id = $2)
	 ORDER BY t.id DESC LIMIT $6`

// Só a transferência da própria pessoa usa a chave que ela mandou; o índice único é o de idempotency. Quem a pediu a vê.
const historyByKey = `
	SELECT id FROM transactions
	 WHERE initiated_by = $1 AND type = 'transfer' AND idempotency_key = $7
	   AND ($2::uuid IS NULL OR $2 IN (source_account_id, destination_account_id)) AND id < $3
	   AND ($4::text IS NULL OR type = $4) AND ($5::text IS NULL OR status = $5)
	 LIMIT $6`

// A ordem é a do lançamento; o cursor, o id da transação, que aparece uma só vez por carteira. Os dias são os de São
// Paulo, pela hora da transação.
const statementLines = `
	SELECT e.transaction_id, e.amount_cents, e.balance_after_cents
	  FROM accounts a
	  JOIN ledger_entries e ON e.account_id = a.id
	  JOIN transactions t ON t.id = e.transaction_id
	 WHERE a.id = $1 AND a.user_id = $2
	   AND e.id < coalesce((SELECT id FROM ledger_entries WHERE account_id = $1 AND transaction_id = $3),
	                       CASE WHEN $3 = 'ffffffff-ffff-ffff-ffff-ffffffffffff'::uuid THEN 9223372036854775807 ELSE 0 END)
	   AND ($4::date IS NULL OR t.created_at >= $4::date::timestamp AT TIME ZONE 'America/Sao_Paulo')
	   AND ($5::date IS NULL OR t.created_at < ($5::date + 1)::timestamp AT TIME ZONE 'America/Sao_Paulo')
	 ORDER BY e.id DESC LIMIT $6`

// Uma linha por dia, hoje e os 29 anteriores, com o saldo total repetido: um comando só, um retrato só do banco.
// O id é um UUID v7 e nunca é anterior ao business_day: o piso deixa o índice ler só o período, com um dia de folga.
// O movimento sai dos lançamentos, que só as concluídas têm.
const dashboardDays = `
	WITH period AS (SELECT (now() AT TIME ZONE 'America/Sao_Paulo')::date AS today),
	floor AS (SELECT (lpad(to_hex((extract(epoch FROM (today - 30)::timestamp AT TIME ZONE 'America/Sao_Paulo') * 1000)::bigint),
	                       12, '0') || repeat('0', 20))::uuid AS id FROM period),
	moves AS (
	  SELECT t.business_day AS day, e.amount_cents
	    FROM accounts a CROSS JOIN LATERAL (
	         SELECT id, business_day, destination_account_id AS other FROM transactions
	          WHERE source_account_id = a.id AND id >= (SELECT id FROM floor)
	         UNION ALL
	         SELECT id, business_day, source_account_id FROM transactions
	          WHERE destination_account_id = a.id AND id >= (SELECT id FROM floor)) t
	    JOIN ledger_entries e ON e.transaction_id = t.id AND e.account_id = a.id
	    JOIN accounts o ON o.id = t.other
	   WHERE a.user_id = $1 AND o.user_id IS DISTINCT FROM $1)
	SELECT period.today - back,
	       coalesce(sum(amount_cents) FILTER (WHERE amount_cents > 0), 0)::bigint,
	       coalesce(-sum(amount_cents) FILTER (WHERE amount_cents < 0), 0)::bigint,
	       (SELECT coalesce(sum(balance_cents), 0)::bigint FROM accounts WHERE user_id = $1)
	  FROM period CROSS JOIN generate_series(0, 29) AS back
	  LEFT JOIN moves ON moves.day = period.today - back
	 GROUP BY period.today, back ORDER BY back DESC`

// AppHandler tem as operações do cliente.
type AppHandler struct{ pool *pgxpool.Pool }

// NewAppHandler é chamado uma vez, ao iniciar o processo. Um erro impede o início.
func NewAppHandler(pool *pgxpool.Pool) (AppHandler, error) { return AppHandler{pool}, nil }

func (h AppHandler) ListTransactions(ctx context.Context, req appapi.ListTransactionsRequestObject) (appapi.ListTransactionsResponseObject, error) {
	s, _ := session.From(ctx) // o middleware só deixa passar com sessão
	p := req.Params
	before, size, err := web.Page(p.Cursor, p.Limit)
	if err != nil {
		return nil, err
	}
	switch {
	case p.Type != nil && !p.Type.Valid():
		return nil, web.Invalid(web.Field{Name: "type", Message: "Escolha um tipo da lista."})
	case p.Status != nil && !p.Status.Valid():
		return nil, web.Invalid(web.Field{Name: "status", Message: "Escolha uma situação da lista."})
	}

	var items []appapi.Transaction
	err = db.InTx(ctx, h.pool, func(tx pgx.Tx) error {
		if p.WalletId != nil {
			if err := owns(ctx, tx, s.UserID, *p.WalletId); err != nil {
				return err
			}
		}
		sql, args := historyIDs, []any{s.UserID, p.WalletId, before, p.Type, p.Status, size + 1}
		if p.IdempotencyKey != nil {
			sql, args = historyByKey, append(args, *p.IdempotencyKey)
		}
		rows, _ := tx.Query(ctx, sql, args...) // CollectRows devolve o erro
		ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
		items, err = transactionview.Load(ctx, tx, s.UserID, ids...)
		return err
	})
	if err != nil {
		return nil, err
	}
	items, next := web.Cut(items, size, func(t appapi.Transaction) uuid.UUID { return t.Id })
	return appapi.ListTransactions200JSONResponse{Items: items, NextCursor: next}, nil
}

func (h AppHandler) GetTransaction(ctx context.Context, req appapi.GetTransactionRequestObject) (appapi.GetTransactionResponseObject, error) {
	s, _ := session.From(ctx)
	var found []appapi.Transaction
	err := db.InTx(ctx, h.pool, func(tx pgx.Tx) (err error) {
		found, err = transactionview.Load(ctx, tx, s.UserID, req.TransactionId)
		return err
	})
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, web.ErrNotFound
	}
	return appapi.GetTransaction200JSONResponse(found[0]), nil
}

type line struct {
	Transaction     uuid.UUID
	Amount, Balance int64
}

func (h AppHandler) GetStatement(ctx context.Context, req appapi.GetStatementRequestObject) (appapi.GetStatementResponseObject, error) {
	s, _ := session.From(ctx)
	p := req.Params
	before, size, err := web.Page(p.Cursor, p.Limit)
	if err != nil {
		return nil, err
	}
	if p.From != nil && p.To != nil && p.From.After(p.To.Time) {
		return nil, web.Invalid(web.Field{Name: "from", Message: "Escolha um começo que não seja depois do fim."})
	}
	var from, to any
	if p.From != nil {
		from = p.From.Time
	}
	if p.To != nil {
		to = p.To.Time
	}

	var (
		lines []line
		views []appapi.Transaction
		next  *string
	)
	err = db.InTx(ctx, h.pool, func(tx pgx.Tx) error {
		if err := owns(ctx, tx, s.UserID, req.WalletId); err != nil {
			return err
		}
		rows, _ := tx.Query(ctx, statementLines, req.WalletId, s.UserID, before, from, to, size+1)
		all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[line])
		if err != nil {
			return err
		}
		lines, next = web.Cut(all, size, func(l line) uuid.UUID { return l.Transaction })
		ids := make([]uuid.UUID, len(lines))
		for i, l := range lines {
			ids[i] = l.Transaction
		}
		views, err = transactionview.Load(ctx, tx, s.UserID, ids...)
		return err
	})
	if err != nil {
		return nil, err
	}

	items := make([]appapi.StatementEntry, len(lines))
	for i, l := range lines {
		// Quem tem lançamento na carteira vê a transação: views vem completa e na mesma ordem.
		v := views[slices.IndexFunc(views, func(v appapi.Transaction) bool { return v.Id == l.Transaction })]
		other := v.Source
		if l.Amount < 0 {
			other = v.Destination
		}
		items[i] = appapi.StatementEntry{TransactionId: v.Id, Type: v.Type, AmountCents: l.Amount, BalanceAfterCents: l.Balance,
			CounterpartyLabel: other.Label, Description: v.Description, CreatedAt: v.CreatedAt}
	}
	return appapi.GetStatement200JSONResponse{Items: items, NextCursor: next}, nil
}

func (h AppHandler) GetDashboard(ctx context.Context, _ appapi.GetDashboardRequestObject) (appapi.GetDashboardResponseObject, error) {
	s, _ := session.From(ctx)
	var out appapi.GetDashboard200JSONResponse
	err := db.InTx(ctx, h.pool, func(tx pgx.Tx) error {
		out = appapi.GetDashboard200JSONResponse{}
		rows, _ := tx.Query(ctx, dashboardDays, s.UserID)
		defer rows.Close()
		for rows.Next() {
			out.Days = slices.Grow(out.Days, 1)[:len(out.Days)+1]
			day := &out.Days[len(out.Days)-1]
			if err := rows.Scan(&day.Date.Time, &day.InCents, &day.OutCents, &out.TotalBalanceCents); err != nil {
				return err
			}
			out.InCents += day.InCents
			out.OutCents += day.OutCents
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// owns: a carteira de outra pessoa responde como a que não existe.
func owns(ctx context.Context, tx pgx.Tx, user, wallet uuid.UUID) error {
	var mine bool
	err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM accounts WHERE id = $1 AND user_id = $2)", wallet, user).Scan(&mine)
	if err == nil && !mine {
		return web.ErrNotFound
	}
	return err
}
