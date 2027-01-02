package administration

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"flowbank/core/internal/adminapi"
	"flowbank/core/internal/session"
	"flowbank/core/internal/web"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/platform/telemetry"
)

var (
	errActionExists = web.Problem{Status: http.StatusConflict, Code: "action_exists",
		Title: "Já existe um pedido em aberto deste tipo para o mesmo alvo."}
	errSecondPerson = web.Problem{Status: http.StatusForbidden, Code: "second_person_required",
		Title: "Outro administrador precisa confirmar este pedido."}
	errAlreadyDecided = web.Problem{Status: http.StatusConflict, Code: "already_decided",
		Title: "Este pedido já foi decidido, cancelado ou venceu."}
)

// actionColumns são os campos de adminapi.AdminAction.
const actionColumns = `id, kind, target_user_id AS user_id, target_wallet_id AS wallet_id, target_deposit_id AS deposit_id,
	new_limit_cents, reason, status, requested_by, requested_at, decided_by, decided_at`

// ListActions lista os atos de qualquer tipo. Não pede código nem é auditada.
func (h AdminHandler) ListActions(ctx context.Context, r adminapi.ListActionsRequestObject) (adminapi.ListActionsResponseObject, error) {
	before, size, err := web.Page(r.Params.Cursor, r.Params.Limit)
	if err != nil {
		return nil, err
	}
	if s := r.Params.Status; s != nil && !s.Valid() {
		return nil, web.Invalid(web.Field{Name: "status", Message: "Situação desconhecida."})
	}
	var found []adminapi.AdminAction
	err = db.InTx(ctx, h.pool, func(tx pgx.Tx) (err error) {
		rows, _ := tx.Query(ctx, "SELECT "+actionColumns+` FROM admin_actions
			WHERE id < $1 AND ($2::text IS NULL OR status = $2) ORDER BY id DESC LIMIT $3`, before, r.Params.Status, size+1)
		found, err = pgx.CollectRows(rows, pgx.RowToStructByName[adminapi.AdminAction]) // devolve o erro de Query
		return err
	})
	if err != nil {
		return nil, err
	}
	items, next := web.Cut(found, size, func(a adminapi.AdminAction) uuid.UUID { return a.Id })
	return adminapi.ListActions200JSONResponse{Items: items, NextCursor: next}, nil
}

// CreateAction bloqueia uma carteira na hora, ou pede o desbloqueio, que outra pessoa confirma.
func (h AdminHandler) CreateAction(ctx context.Context, r adminapi.CreateActionRequestObject) (adminapi.CreateActionResponseObject, error) {
	kind := r.Body.Kind
	var wrong []web.Field
	switch {
	case !kind.Valid():
		wrong = append(wrong, web.Field{Name: "kind", Message: "Tipo de ato desconhecido."})
	case kind != adminapi.FreezeWallet && kind != adminapi.UnfreezeWallet:
		return nil, web.ErrNotImplemented
	case r.Body.WalletId == nil:
		wrong = append(wrong, web.Field{Name: "wallet_id", Message: "Escolha uma carteira."})
	}
	reason, problem := web.Text(r.Body.Reason, 1, 500)
	if problem != "" {
		wrong = append(wrong, web.Field{Name: "reason", Message: problem})
	}
	if len(wrong) > 0 {
		return nil, web.Invalid(wrong...)
	}
	var a adminapi.AdminAction
	err := h.act(ctx, func(tx pgx.Tx, admin uuid.UUID) error {
		// Sem trava: a do gatilho vem antes da carteira, e travá-la aqui cruzaria com outro bloqueio.
		var free bool
		err := tx.QueryRow(ctx, "SELECT frozen_at IS NULL FROM accounts WHERE id = $1 AND kind = 'wallet'", r.Body.WalletId).Scan(&free)
		if err != nil {
			return err
		}
		if free && kind == adminapi.UnfreezeWallet {
			return web.Invalid(web.Field{Name: "wallet_id", Message: "Esta carteira não está bloqueada."})
		}
		rows, _ := tx.Query(ctx, `INSERT INTO admin_actions (kind, target_wallet_id, reason, requested_by, trace_id)
			VALUES ($1, $2, $3, $4, $5) RETURNING `+actionColumns, kind, r.Body.WalletId, reason, admin, telemetry.TraceID(ctx))
		a, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[adminapi.AdminAction])
		return err
	})
	if err != nil {
		return nil, err
	}
	return adminapi.CreateAction201JSONResponse(a), nil
}

// ConfirmAction aplica o pedido de outra pessoa. O efeito é do gatilho.
func (h AdminHandler) ConfirmAction(ctx context.Context, r adminapi.ConfirmActionRequestObject) (adminapi.ConfirmActionResponseObject, error) {
	var a adminapi.AdminAction
	err := h.act(ctx, func(tx pgx.Tx, admin uuid.UUID) (err error) {
		rows, _ := tx.Query(ctx, `UPDATE admin_actions SET status = 'applied', decided_by = $2, decided_at = clock_timestamp()
			WHERE id = $1 RETURNING `+actionColumns, r.ActionId, admin)
		a, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[adminapi.AdminAction])
		return err
	})
	if err != nil {
		return nil, err
	}
	return adminapi.ConfirmAction200JSONResponse(a), nil
}

// DenyAction recusa o pedido. Quem pediu também pode: é a desistência.
func (h AdminHandler) DenyAction(ctx context.Context, r adminapi.DenyActionRequestObject) (adminapi.DenyActionResponseObject, error) {
	type denied struct {
		adminapi.AdminAction
		Late bool
	}
	var d denied
	err := h.act(ctx, func(tx pgx.Tx, admin uuid.UUID) (err error) {
		rows, _ := tx.Query(ctx, `UPDATE admin_actions SET status = 'denied', decided_by = $2, decided_at = clock_timestamp()
			WHERE id = $1 RETURNING `+actionColumns+`, requested_at < clock_timestamp() - interval '24 hours' AS late`, r.ActionId, admin)
		d, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[denied])
		if err == nil && d.Late {
			return errAlreadyDecided // o banco aceitaria recusar um pedido vencido; o erro desfaz a transação
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return adminapi.DenyAction200JSONResponse(d.AdminAction), nil
}

// act é a transação das três escritas: exige o código recente antes de write e traduz a recusa do banco. A ordem das
// travas é a de session.RecentCode: a própria linha em users, a sessão e só então admin_actions.
func (h AdminHandler) act(ctx context.Context, write func(tx pgx.Tx, admin uuid.UUID) error) error {
	s, _ := session.From(ctx)
	err := db.InTx(ctx, h.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT FROM users WHERE id = $1 FOR SHARE", s.UserID); err != nil {
			return err
		}
		recent, err := session.RecentCode(ctx, tx, s)
		if err != nil {
			return err
		}
		if !recent {
			return web.ErrStepUpRequired
		}
		return write(tx, s.UserID)
	})
	if errors.Is(err, pgx.ErrNoRows) { // a carteira ou o ato
		return web.ErrNotFound
	}
	pg, ok := errors.AsType[*pgconn.PgError](err)
	switch {
	case !ok:
	case pg.Code == "23505" && pg.ConstraintName == "admin_actions_single":
		return errActionExists
	case pg.Code == "23514" && pg.ConstraintName == "second_person":
		return errSecondPerson
	case pg.Code == "FB003":
		return errAlreadyDecided
	case pg.Code == "FB004":
		return web.ErrNotFound
	}
	return err
}
