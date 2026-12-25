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
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var (
	// ErrNotImplemented: a função ainda é só a assinatura.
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
	return nil, ErrNotImplemented
}

// Transfer grava a transferência. Quem chama já travou as duas contas com Lock e já decidiu se ela é rejeitada.
func Transfer(ctx context.Context, tx pgx.Tx, p TransferParams) (transactionID uuid.UUID, err error) {
	return uuid.Nil, ErrNotImplemented
}

// CreditDeposit credita um pedido de depósito e trava as contas de que precisa. Quem chama já travou o pedido e muda
// a situação dele para 'credited' na mesma transação, antes ou depois. A chave da transação é o id do pedido, e o
// request_hash é copiado dele.
func CreditDeposit(ctx context.Context, tx pgx.Tx, depositID uuid.UUID, traceID string) (transactionID uuid.UUID, err error) {
	return uuid.Nil, ErrNotImplemented
}

// Reverse devolve o dinheiro de um pedido de estorno e trava as contas de que precisa. Quem chama já travou o pedido e
// muda a situação dele para 'approved' na mesma transação, antes ou depois. A chave da transação é o id do pedido, e o
// request_hash é copiado dele, não da transferência original.
func Reverse(ctx context.Context, tx pgx.Tx, reversalRequestID uuid.UUID, traceID string) (transactionID uuid.UUID, err error) {
	return uuid.Nil, ErrNotImplemented
}
