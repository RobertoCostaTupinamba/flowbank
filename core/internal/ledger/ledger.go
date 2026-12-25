// Package ledger é o único caminho do Go para mover dinheiro. As quatro funções exigem uma transação aberta por quem
// chama e não fazem COMMIT. Parte das conferências do banco só acontece no COMMIT, e o erro delas aparece nele.
//
// Um erro do banco volta inteiro ou embrulhado com %w: db.InTx e quem chama decidem pelo SQLSTATE e pelo nome da
// restrição. Faltar saldo é uma violação de wallet_not_negative, também em Reverse. Um pedido inexistente e a segunda
// chamada para o mesmo pedido dão erro na própria chamada, mas qual erro não está definido: ninguém deve interpretá-lo.
//
// As assinaturas estão congeladas: depósitos e estornos dependem delas. O comportamento está em ledgertest.Contract.
package ledger

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var (
	// ErrNotImplemented: nenhuma função daqui o devolve mais. ledgertest.Contract ainda o usa para pular um caso.
	ErrNotImplemented = errors.New("ledger: ainda não implementado")
	// ErrAccountNotFound: Lock recebeu um id que não é de nenhuma conta.
	ErrAccountNotFound = errors.New("ledger: conta inexistente")
)

// Account é uma conta lida com a trava obtida: os valores são os atuais até o fim da transação.
type Account struct {
	ID           uuid.UUID
	UserID       *uuid.UUID // nil na conta do provedor
	BalanceCents int64
	FrozenAt     *time.Time
}

// TransferParams descreve uma transferência já decidida por quem chama.
type TransferParams struct {
	InitiatedBy, SourceID, DestinationID uuid.UUID
	AmountCents                          int64
	Description                          *string
	IdempotencyKey                       uuid.UUID
	RequestHash                          [32]byte
	TraceID                              string
	RejectionCode                        string // vazio: concluída, com dois lançamentos. Preenchido: rejeitada, sem lançamento
}

// Lock trava as contas em ordem de id e as devolve na ordem pedida. Um id inexistente dá ErrAccountNotFound.
func Lock(ctx context.Context, tx pgx.Tx, ids ...uuid.UUID) ([]Account, error) {
	// Em READ COMMITTED, quem esperou pela trava recebe a linha como ela ficou, e não como era ao começar.
	rows, err := tx.Query(ctx, "SELECT id, user_id, balance_cents, frozen_at FROM accounts WHERE id = ANY($1) ORDER BY id FOR UPDATE", ids)
	if err != nil {
		return nil, err
	}
	locked, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Account])
	if err != nil {
		return nil, err
	}
	accounts := make([]Account, len(ids))
	for i, id := range ids {
		at := slices.IndexFunc(locked, func(a Account) bool { return a.ID == id })
		if at < 0 {
			return nil, ErrAccountNotFound
		}
		accounts[i] = locked[at]
	}
	return accounts, nil
}

// Transfer grava a transferência. Quem chama já travou as duas contas com Lock e já decidiu se ela é rejeitada.
func Transfer(ctx context.Context, tx pgx.Tx, p TransferParams) (transactionID uuid.UUID, err error) {
	return record(ctx, tx, "transfer", p, nil, nil)
}

// CreditDeposit credita um pedido de depósito e trava as contas de que precisa. Quem chama já travou o pedido e muda
// a situação dele para 'credited' na mesma transação, antes ou depois. A chave da transação é o id do pedido, e o
// request_hash é copiado dele.
func CreditDeposit(ctx context.Context, tx pgx.Tx, depositID uuid.UUID, traceID string) (transactionID uuid.UUID, err error) {
	p := TransferParams{IdempotencyKey: depositID, TraceID: traceID}
	var hash []byte
	err = tx.QueryRow(ctx, `
		SELECT s.id, d.wallet_id, d.amount_cents, d.user_id, d.request_hash
		  FROM deposits d, accounts s WHERE d.id = $1 AND s.kind = 'provider_settlement'`, depositID).
		Scan(&p.SourceID, &p.DestinationID, &p.AmountCents, &p.InitiatedBy, &hash)
	if err != nil {
		return uuid.Nil, err
	}
	copy(p.RequestHash[:], hash)
	return lockAndRecord(ctx, tx, "deposit", p, &depositID, nil)
}

// Reverse devolve o dinheiro de um pedido de estorno e trava as contas de que precisa. Quem chama já travou o pedido e
// muda a situação dele para 'approved' na mesma transação, antes ou depois. A chave da transação é o id do pedido, e o
// request_hash é copiado dele, não da transferência original.
func Reverse(ctx context.Context, tx pgx.Tx, reversalRequestID uuid.UUID, traceID string) (transactionID uuid.UUID, err error) {
	p := TransferParams{IdempotencyKey: reversalRequestID, TraceID: traceID}
	var original uuid.UUID
	var hash []byte
	err = tx.QueryRow(ctx, `
		SELECT t.id, t.destination_account_id, t.source_account_id, t.amount_cents, r.requested_by, r.request_hash
		  FROM reversal_requests r JOIN transactions t ON t.id = r.transaction_id WHERE r.id = $1`, reversalRequestID).
		Scan(&original, &p.SourceID, &p.DestinationID, &p.AmountCents, &p.InitiatedBy, &hash)
	if err != nil {
		return uuid.Nil, err
	}
	copy(p.RequestHash[:], hash)
	return lockAndRecord(ctx, tx, "reversal", p, nil, &original)
}

// lockAndRecord trava as contas antes de gravar: a chave estrangeira de transactions também as trava, e fora de ordem.
func lockAndRecord(ctx context.Context, tx pgx.Tx, kind string, p TransferParams, depositID, reverses *uuid.UUID) (uuid.UUID, error) {
	if _, err := Lock(ctx, tx, p.SourceID, p.DestinationID); err != nil {
		return uuid.Nil, err
	}
	return record(ctx, tx, kind, p, depositID, reverses)
}

// record grava a transação e, se ela não for rejeitada, os dois lançamentos. Saldos, limite do dia e evento são dos
// gatilhos do banco.
func record(ctx context.Context, tx pgx.Tx, kind string, p TransferParams, depositID, reverses *uuid.UUID) (id uuid.UUID, err error) {
	err = tx.QueryRow(ctx, `
		INSERT INTO transactions (type, status, rejection_code, source_account_id, destination_account_id, amount_cents, description,
		                          deposit_id, reverses_transaction_id, initiated_by, idempotency_key, request_hash, trace_id)
		VALUES ($1, CASE $2 WHEN '' THEN 'completed' ELSE 'rejected' END, nullif($2, ''), $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		RETURNING id`, kind, p.RejectionCode, p.SourceID, p.DestinationID, p.AmountCents, p.Description,
		depositID, reverses, p.InitiatedBy, p.IdempotencyKey, p.RequestHash[:], p.TraceID).Scan(&id)
	if err != nil {
		return uuid.Nil, err
	}
	if p.RejectionCode != "" {
		return id, nil
	}
	_, err = tx.Exec(ctx, "INSERT INTO ledger_entries (transaction_id, account_id, amount_cents) VALUES ($1, $2, -$4::bigint), ($1, $3, $4)",
		id, p.SourceID, p.DestinationID, p.AmountCents)
	if err != nil {
		return uuid.Nil, err
	}
	return id, nil
}
