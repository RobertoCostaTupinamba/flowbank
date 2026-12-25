package ledgertest

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"flowbank/core/internal/ledger"
)

// Fake move dinheiro com SQL direto, sem nenhuma conferência no Go: quem recusa é o banco. Serve a quem depende do
// ledger enquanto o verdadeiro não chega. Cumpre Contract.
var Fake = Ledger{Lock: lock, Transfer: transfer, CreditDeposit: creditDeposit, Reverse: reverse}

func lock(ctx context.Context, tx pgx.Tx, ids ...uuid.UUID) ([]ledger.Account, error) {
	rows, err := tx.Query(ctx, "SELECT id, user_id, balance_cents, frozen_at FROM accounts WHERE id = ANY($1) ORDER BY id FOR UPDATE", ids)
	if err != nil {
		return nil, err
	}
	locked, err := pgx.CollectRows(rows, pgx.RowToStructByPos[ledger.Account])
	if err != nil {
		return nil, err
	}
	byID := map[uuid.UUID]ledger.Account{}
	for _, a := range locked {
		byID[a.ID] = a
	}
	accounts := make([]ledger.Account, len(ids))
	for i, id := range ids {
		a, ok := byID[id]
		if !ok {
			return nil, ledger.ErrAccountNotFound
		}
		accounts[i] = a
	}
	return accounts, nil
}

// movement é o que muda de um tipo de transação para outro.
type movement struct {
	kind                string
	depositID, reverses *uuid.UUID
	ledger.TransferParams
}

func insert(ctx context.Context, tx pgx.Tx, m movement) (id uuid.UUID, err error) {
	err = tx.QueryRow(ctx, `
		INSERT INTO transactions (type, status, rejection_code, source_account_id, destination_account_id, amount_cents, description,
		                          deposit_id, reverses_transaction_id, initiated_by, idempotency_key, request_hash, trace_id)
		VALUES ($1, CASE $2 WHEN '' THEN 'completed' ELSE 'rejected' END, nullif($2, ''), $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		RETURNING id`, m.kind, m.RejectionCode, m.SourceID, m.DestinationID, m.AmountCents, m.Description,
		m.depositID, m.reverses, m.InitiatedBy, m.IdempotencyKey, m.RequestHash[:], m.TraceID).Scan(&id)
	if err != nil || m.RejectionCode != "" {
		return id, err
	}
	_, err = tx.Exec(ctx, "INSERT INTO ledger_entries (transaction_id, account_id, amount_cents) VALUES ($1, $2, -$4::bigint), ($1, $3, $4)",
		id, m.SourceID, m.DestinationID, m.AmountCents)
	return id, err
}

func transfer(ctx context.Context, tx pgx.Tx, p ledger.TransferParams) (uuid.UUID, error) {
	return insert(ctx, tx, movement{kind: "transfer", TransferParams: p})
}

func creditDeposit(ctx context.Context, tx pgx.Tx, depositID uuid.UUID, traceID string) (uuid.UUID, error) {
	return settle(ctx, tx, movement{kind: "deposit", depositID: &depositID}, depositID, traceID, `
		SELECT s.id, d.wallet_id, d.amount_cents, d.user_id, d.request_hash
		  FROM deposits d, accounts s WHERE d.id = $1 AND s.kind = 'provider_settlement'`)
}

func reverse(ctx context.Context, tx pgx.Tx, reversalRequestID uuid.UUID, traceID string) (uuid.UUID, error) {
	m := movement{kind: "reversal", reverses: new(uuid.UUID)}
	err := tx.QueryRow(ctx, "SELECT transaction_id FROM reversal_requests WHERE id = $1", reversalRequestID).Scan(m.reverses)
	if err != nil {
		return uuid.Nil, err
	}
	return settle(ctx, tx, m, reversalRequestID, traceID, `
		SELECT t.destination_account_id, t.source_account_id, t.amount_cents, r.requested_by, r.request_hash
		  FROM reversal_requests r JOIN transactions t ON t.id = r.transaction_id WHERE r.id = $1`)
}

// settle executa um pedido: query devolve origem, destino, valor, autor e resumo dele. As contas são travadas antes do
// INSERT, porque a chave estrangeira também as trava, e fora de ordem.
func settle(ctx context.Context, tx pgx.Tx, m movement, request uuid.UUID, traceID, query string) (uuid.UUID, error) {
	var hash []byte
	err := tx.QueryRow(ctx, query, request).Scan(&m.SourceID, &m.DestinationID, &m.AmountCents, &m.InitiatedBy, &hash)
	if err != nil {
		return uuid.Nil, err
	}
	copy(m.RequestHash[:], hash)
	m.IdempotencyKey, m.TraceID = request, traceID
	if _, err := lock(ctx, tx, m.SourceID, m.DestinationID); err != nil {
		return uuid.Nil, err
	}
	return insert(ctx, tx, m)
}
