// Package notifications atende avisos.
package notifications

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"flowbank/core/internal/appapi"
	"flowbank/core/internal/reporting/transactionview"
	"flowbank/core/internal/session"
	"flowbank/core/internal/web"
)

// AppHandler tem as operações do cliente.
type AppHandler struct{ pool *pgxpool.Pool }

// NewAppHandler é chamado uma vez, ao iniciar o processo. Um erro impede o início.
func NewAppHandler(pool *pgxpool.Pool) (AppHandler, error) { return AppHandler{pool}, nil }

// ListNotifications devolve os avisos de quem pede, do mais novo para o mais antigo.
func (h AppHandler) ListNotifications(ctx context.Context, r appapi.ListNotificationsRequestObject) (appapi.ListNotificationsResponseObject, error) {
	s, _ := session.From(ctx)
	before, size, err := web.Page(r.Params.Cursor, r.Params.Limit)
	if err != nil {
		return nil, err
	}
	var res appapi.ListNotifications200JSONResponse
	if err := h.pool.QueryRow(ctx, "SELECT count(*) FROM notifications WHERE user_id = $1 AND read_at IS NULL", s.UserID).
		Scan(&res.UnreadCount); err != nil {
		return nil, err
	}
	rows, err := h.pool.Query(ctx, `SELECT id, kind, transaction_id, created_at, read_at FROM notifications
		WHERE user_id = $1 AND id < $2 ORDER BY id DESC LIMIT $3`, s.UserID, before, size+1)
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (n appapi.Notification, err error) {
		return n, row.Scan(&n.Id, &n.Kind, &n.TransactionId, &n.CreatedAt, &n.ReadAt)
	})
	if err != nil {
		return nil, err
	}
	res.Items, res.NextCursor = web.Cut(items, size, func(n appapi.Notification) uuid.UUID { return n.Id })
	return res, h.fill(ctx, s.UserID, res.Items)
}

// fill põe o valor e o outro lado, como a pessoa os vê na transação.
func (h AppHandler) fill(ctx context.Context, viewer uuid.UUID, items []appapi.Notification) error {
	var ids []uuid.UUID
	for _, n := range items {
		if n.TransactionId != nil {
			ids = append(ids, *n.TransactionId)
		}
	}
	transactions, err := transactionview.Load(ctx, h.pool, viewer, ids...)
	if err != nil {
		return err
	}
	for i, n := range items {
		for _, t := range transactions {
			if n.TransactionId == nil || *n.TransactionId != t.Id {
				continue
			}
			other := t.Source.Label
			if t.Source.Kind == appapi.OwnWallet {
				other = t.Destination.Label
			}
			items[i].AmountCents, items[i].CounterpartyLabel = &t.AmountCents, &other
		}
	}
	return nil
}

// MarkNotificationRead marca o aviso de quem pede; repetir mantém a primeira data.
func (h AppHandler) MarkNotificationRead(ctx context.Context, r appapi.MarkNotificationReadRequestObject) (appapi.MarkNotificationReadResponseObject, error) {
	s, _ := session.From(ctx)
	tag, err := h.pool.Exec(ctx, "UPDATE notifications SET read_at = coalesce(read_at, clock_timestamp()) WHERE id = $1 AND user_id = $2",
		r.NotificationId, s.UserID)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, web.ErrNotFound
	}
	return appapi.MarkNotificationRead204Response{}, nil
}
