// Package deposits atende pedidos de depósito, cria a cobrança no provedor e credita o que ele diz que foi pago.
package deposits

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"flowbank/core/internal/appapi"
	"flowbank/core/internal/session"
	"flowbank/core/internal/web"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/platform/telemetry"
)

const maxCents = 1_000_000 // também o teto de um dia, que é do banco

var (
	errKeyReused = web.Problem{Status: http.StatusUnprocessableEntity, Code: "idempotency_key_reused",
		Title: "Esta chave já foi usada em outro pedido."}
	errWalletFrozen = web.Problem{Status: http.StatusUnprocessableEntity, Code: "wallet_frozen",
		Title: "Esta carteira está bloqueada e não recebe pedidos de depósito."}
	errDailyLimit = web.Problem{Status: http.StatusUnprocessableEntity, Code: "daily_deposit_limit_exceeded",
		Title: "Você pode pedir até R$ 10.000,00 em depósitos por dia."}
)

// AppHandler tem as operações do cliente.
type AppHandler struct{ pool *pgxpool.Pool }

// NewAppHandler é chamado uma vez, ao iniciar o processo. Um erro impede o início.
func NewAppHandler(pool *pgxpool.Pool) (AppHandler, error) { return AppHandler{pool}, nil }

// ListDeposits lista os pedidos da pessoa, ou só o da chave.
func (h AppHandler) ListDeposits(ctx context.Context, r appapi.ListDepositsRequestObject) (appapi.ListDepositsResponseObject, error) {
	before, size, err := web.Page(r.Params.Cursor, r.Params.Limit)
	if err != nil {
		return nil, err
	}
	s, _ := session.From(ctx)
	var found []appapi.Deposit
	err = db.InTx(ctx, h.pool, func(tx pgx.Tx) (err error) {
		found, err = load(ctx, tx, "d.user_id = $1 AND d.id < $2 AND ($3::uuid IS NULL OR d.idempotency_key = $3) ORDER BY d.id DESC LIMIT $4",
			s.UserID, before, r.Params.IdempotencyKey, size+1)
		return err
	})
	if err != nil {
		return nil, err
	}
	items, next := web.Cut(found, size, func(d appapi.Deposit) uuid.UUID { return d.Id })
	return appapi.ListDeposits200JSONResponse{Items: items, NextCursor: next}, nil
}

// GetDeposit mostra um pedido da pessoa.
func (h AppHandler) GetDeposit(ctx context.Context, r appapi.GetDepositRequestObject) (appapi.GetDepositResponseObject, error) {
	s, _ := session.From(ctx)
	var found []appapi.Deposit
	err := db.InTx(ctx, h.pool, func(tx pgx.Tx) (err error) {
		found, err = load(ctx, tx, "d.user_id = $1 AND d.id = $2", s.UserID, r.DepositId)
		return err
	})
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, web.ErrNotFound
	}
	return appapi.GetDeposit200JSONResponse(found[0]), nil
}

// CreateDeposit grava o pedido. A cobrança e o crédito são do core-worker.
func (h AppHandler) CreateDeposit(ctx context.Context, r appapi.CreateDepositRequestObject) (appapi.CreateDepositResponseObject, error) {
	var wrong []web.Field
	if r.Body.WalletId == uuid.Nil {
		wrong = append(wrong, web.Field{Name: "wallet_id", Message: "Escolha uma carteira."})
	}
	if r.Body.AmountCents < 1 || r.Body.AmountCents > maxCents {
		wrong = append(wrong, web.Field{Name: "amount_cents", Message: "Use um valor de R$ 0,01 a R$ 10.000,00."})
	}
	if len(wrong) > 0 {
		return nil, web.Invalid(wrong...)
	}
	s, _ := session.From(ctx)
	trace := telemetry.TraceID(ctx)
	hash := sha256.Sum256(fmt.Appendf(nil, "deposit\n%s\n%d", r.Body.WalletId, r.Body.AmountCents))

	var response appapi.CreateDeposit202JSONResponse
	err := db.InTx(ctx, h.pool, func(tx pgx.Tx) error {
		id, replayed, err := request(ctx, tx, s.UserID, r, hash[:], trace)
		if err != nil {
			return err
		}
		found, err := load(ctx, tx, "d.user_id = $1 AND d.id = $2", s.UserID, id)
		if err != nil {
			return err
		}
		response.Body = found[0]
		response.Headers.IdempotentReplayed = nil
		if replayed {
			response.Headers.IdempotentReplayed = &replayed
		}
		return nil
	})
	if pg, ok := errors.AsType[*pgconn.PgError](err); ok && pg.Code == "FB001" {
		return nil, errDailyLimit
	}
	if err != nil {
		return nil, err
	}
	return response, nil
}

// request devolve o pedido que já usou a chave, ou grava um novo. A ordem das travas é a de todo o código: chave,
// carteira e, no gatilho, a soma do dia.
func request(ctx context.Context, tx pgx.Tx, user uuid.UUID, r appapi.CreateDepositRequestObject, hash []byte, trace string) (id uuid.UUID, replayed bool, err error) {
	key := r.Params.IdempotencyKey
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1::text || ':deposit:' || $2::text, 0))", user.String(), key.String()); err != nil {
		return id, false, err
	}
	var same bool
	err = tx.QueryRow(ctx, "SELECT id, request_hash = $3 FROM deposits WHERE user_id = $1 AND idempotency_key = $2", user, key, hash).Scan(&id, &same)
	if err == nil && !same {
		return id, false, errKeyReused
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return id, true, err
	}

	// FOR SHARE espera um bloqueio em andamento. Sem ela, ele apareceria só no gatilho do banco, como defeito.
	var frozen bool
	err = tx.QueryRow(ctx, "SELECT frozen_at IS NOT NULL FROM accounts WHERE id = $1 AND user_id = $2 FOR SHARE", r.Body.WalletId, user).Scan(&frozen)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return id, false, web.NotFoundIn("wallet_id")
	case err != nil:
		return id, false, err
	case frozen:
		return id, false, errWalletFrozen
	}
	err = tx.QueryRow(ctx, `INSERT INTO deposits (user_id, wallet_id, amount_cents, idempotency_key, request_hash, trace_id)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`, user, r.Body.WalletId, r.Body.AmountCents, key, hash, trace).Scan(&id)
	return id, false, err
}

// load lê pedidos como a pessoa os vê. where é sempre um texto deste arquivo e sempre filtra por d.user_id. O endereço
// de pagamento só sai enquanto serve para pagar.
func load(ctx context.Context, tx pgx.Tx, where string, args ...any) ([]appapi.Deposit, error) {
	rows, err := tx.Query(ctx, `
		SELECT d.id, d.wallet_id, d.amount_cents, d.status, CASE d.status WHEN 'awaiting_payment' THEN d.payment_url END, t.id, d.created_at
		  FROM deposits d LEFT JOIN transactions t ON t.deposit_id = d.id WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (d appapi.Deposit, err error) {
		err = row.Scan(&d.Id, &d.WalletId, &d.AmountCents, &d.Status, &d.PaymentUrl, &d.TransactionId, &d.CreatedAt)
		return d, err
	})
}
