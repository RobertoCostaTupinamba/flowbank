package payments

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"flowbank/core/internal/appapi"
	"flowbank/core/internal/ledger"
	"flowbank/core/internal/reporting/transactionview"
	"flowbank/core/internal/session"
	"flowbank/core/internal/web"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/platform/fault"
	"flowbank/pkg/platform/telemetry"
)

const (
	maxAmount      = 100_000_000
	withoutCode    = 100_000 // o total do dia, para outras pessoas, que não pede código do aplicativo
	limitExceeded  = "FB001" // o banco recusou pelo limite: ele baixou depois da decisão
	maxDescription = 140
)

var (
	errKeyReused = web.Problem{Status: http.StatusUnprocessableEntity, Code: "idempotency_key_reused",
		Title: "Esta operação já foi enviada com outros dados."}
	errSecondFactorRequired = web.Problem{Status: http.StatusForbidden, Code: "second_factor_required",
		Title: "Para enviar mais de R$ 1.000,00 no dia, ligue o segundo fator."}
	errSecondFactorTooNew = web.Problem{Status: http.StatusForbidden, Code: "second_factor_too_new",
		Title: "Seu segundo fator foi ligado há menos de 24 horas. Até lá, você pode enviar até R$ 1.000,00 por dia."}
)

var rejections = map[appapi.RejectionCode]string{
	appapi.RejectionCodeWalletFrozen:       "Esta carteira está bloqueada e não pode enviar dinheiro.",
	appapi.RejectionCodeInsufficientFunds:  "Saldo insuficiente.",
	appapi.RejectionCodeDailyLimitExceeded: "Esta transferência passa do seu limite diário.",
}

// CreateTransfer segue "Transferência passo a passo" de docs/architecture/regras-financeiras.md.
func (h AppHandler) CreateTransfer(ctx context.Context, req appapi.CreateTransferRequestObject) (appapi.CreateTransferResponseObject, error) {
	s, _ := session.From(ctx) // o middleware só deixa passar com sessão
	p, err := transferParams(ctx, s, req)
	if err != nil {
		return nil, err
	}
	var id uuid.UUID
	var replayed *bool // nil não envia o cabeçalho
	var t appapi.Transaction
	err = db.InTx(ctx, h.pool, func(tx pgx.Tx) error {
		id, replayed = uuid.Nil, nil // a tentativa anterior pode ter chegado até aqui
		if err := find(ctx, tx, p, &id); err != nil {
			return err
		}
		if id != uuid.Nil {
			replayed = new(true)
		} else if id, err = transfer(ctx, tx, s, p); err != nil {
			return err
		}
		seen, err := transactionview.Load(ctx, tx, s.UserID, id)
		if err != nil {
			return err
		}
		if len(seen) != 1 {
			return errors.New("payments: a transação gravada não aparece para quem a pediu")
		}
		t = seen[0]
		return fault.Point(ctx, "api.before_commit", p.IdempotencyKey.String())
	}, limitExceeded)
	if err != nil {
		return nil, err
	}
	if err := fault.Point(ctx, "api.after_commit", p.IdempotencyKey.String()); err != nil {
		return nil, err
	}
	if t.RejectionCode != nil {
		// Não é um web.Problem: a repetição leva um cabeçalho que ele não tem.
		return appapi.CreateTransfer422ApplicationProblemPlusJSONResponse{
			UnprocessableApplicationProblemPlusJSONResponse: appapi.UnprocessableApplicationProblemPlusJSONResponse{
				Body: appapi.Problem{Status: http.StatusUnprocessableEntity, Code: appapi.ProblemCode(*t.RejectionCode),
					Title: rejections[*t.RejectionCode], TransactionId: &id, TraceId: &p.TraceID},
				Headers: appapi.UnprocessableResponseHeaders{IdempotentReplayed: replayed},
			}}, nil
	}
	return appapi.CreateTransfer201JSONResponse{Body: t, Headers: appapi.CreateTransfer201ResponseHeaders{IdempotentReplayed: replayed}}, nil
}

// transferParams valida o pedido, com todos os campos fora da regra de uma vez.
func transferParams(ctx context.Context, s session.Session, req appapi.CreateTransferRequestObject) (p ledger.TransferParams, err error) {
	in := req.Body
	var invalid []web.Field
	refuse := func(name, message string) { invalid = append(invalid, web.Field{Name: name, Message: message}) }
	if in.SourceWalletId == uuid.Nil {
		refuse("source_wallet_id", "Escolha a carteira de origem.")
	}
	if in.DestinationWalletId == uuid.Nil {
		refuse("destination_wallet_id", "Informe a carteira de destino.")
	} else if in.DestinationWalletId == in.SourceWalletId {
		refuse("destination_wallet_id", "Escolha uma carteira diferente da de origem.")
	}
	if in.AmountCents < 1 || in.AmountCents > maxAmount {
		refuse("amount_cents", "Informe um valor de R$ 0,01 a R$ 1.000.000,00.")
	}
	description := ""
	if in.Description != nil {
		var problem string
		if description, problem = web.Text(*in.Description, 0, maxDescription); problem != "" {
			refuse("description", problem)
		}
	}
	if len(invalid) > 0 {
		return p, web.Invalid(invalid...)
	}
	p = ledger.TransferParams{InitiatedBy: s.UserID, SourceID: in.SourceWalletId, DestinationID: in.DestinationWalletId,
		AmountCents: in.AmountCents, IdempotencyKey: req.Params.IdempotencyKey, TraceID: telemetry.TraceID(ctx),
		RequestHash: sha256.Sum256(fmt.Appendf(nil, "transfer\n%s\n%s\n%d\n%s", in.SourceWalletId, in.DestinationWalletId, in.AmountCents, description))}
	if description != "" {
		p.Description = &description
	}
	return p, nil
}

// find procura o pedido repetido, com os outros de mesma chave à espera. Sem ele, id fica como está.
func find(ctx context.Context, tx pgx.Tx, p ledger.TransferParams, id *uuid.UUID) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", p.InitiatedBy.String()+":transfer:"+p.IdempotencyKey.String())
	if err != nil {
		return err
	}
	var same bool
	err = tx.QueryRow(ctx, `SELECT id, request_hash = $3 FROM transactions
		WHERE initiated_by = $1 AND type = 'transfer' AND idempotency_key = $2`, p.InitiatedBy, p.IdempotencyKey, p.RequestHash[:]).Scan(id, &same)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil
	case err != nil:
		return err
	case !same:
		return errKeyReused
	}
	return nil
}

// transfer decide e grava, concluída ou rejeitada. As travas vêm na ordem de todo o código: contas, limite do dia, sessão.
func transfer(ctx context.Context, tx pgx.Tx, s session.Session, p ledger.TransferParams) (id uuid.UUID, err error) {
	// O dono e o tipo de uma conta não mudam: podem ser lidos antes da trava, e ninguém trava a carteira que não é sua.
	var mine, exists, toOther bool
	err = tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT FROM accounts WHERE id = $1 AND user_id = $3), count(*) > 0, coalesce(bool_or(user_id <> $3), false)
		  FROM accounts WHERE id = $2 AND kind = 'wallet'`, p.SourceID, p.DestinationID, s.UserID).Scan(&mine, &exists, &toOther)
	if err != nil {
		return uuid.Nil, err
	}
	var missing []string
	if !mine {
		missing = append(missing, "source_wallet_id")
	}
	if !exists {
		missing = append(missing, "destination_wallet_id")
	}
	if missing != nil {
		return uuid.Nil, web.NotFoundIn(missing...)
	}

	accounts, err := ledger.Lock(ctx, tx, p.SourceID, p.DestinationID)
	if err != nil {
		return uuid.Nil, err
	}
	var used, limit int64
	if toOther {
		if err := tx.QueryRow(ctx, "SELECT used, cap FROM lock_daily_transfers($1)", s.UserID).Scan(&used, &limit); err != nil {
			return uuid.Nil, err
		}
	}
	if err := fault.Point(ctx, "api.locked", p.IdempotencyKey.String()); err != nil {
		return uuid.Nil, err
	}

	total := used + p.AmountCents
	switch source := accounts[0]; {
	case source.FrozenAt != nil:
		p.RejectionCode = string(appapi.RejectionCodeWalletFrozen)
	case source.BalanceCents < p.AmountCents:
		p.RejectionCode = string(appapi.RejectionCodeInsufficientFunds)
	case toOther && total > limit:
		p.RejectionCode = string(appapi.RejectionCodeDailyLimitExceeded)
	case toOther && total > withoutCode:
		if err := requireCode(ctx, tx, s); err != nil {
			return uuid.Nil, err
		}
	}
	if id, err = ledger.Transfer(ctx, tx, p); err != nil {
		return uuid.Nil, err
	}
	return id, fault.Point(ctx, "api.entries", p.IdempotencyKey.String())
}

// requireCode exige o segundo fator ligado há 24 horas ou mais e um código recente. O fator é lido antes da sessão: quem o
// troca ou desliga encerra ou renova a sessão na mesma transação, e RecentCode percebe.
func requireCode(ctx context.Context, tx pgx.Tx, s session.Session) error {
	var trusted bool
	err := tx.QueryRow(ctx, `SELECT confirmed_at <= clock_timestamp() - interval '24 hours' FROM second_factors
		WHERE user_id = $1 AND confirmed_at IS NOT NULL`, s.UserID).Scan(&trusted)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errSecondFactorRequired
	case err != nil:
		return err
	case !trusted:
		return errSecondFactorTooNew
	}
	recent, err := session.RecentCode(ctx, tx, s)
	if err == nil && !recent {
		err = web.ErrStepUpRequired
	}
	return err
}
