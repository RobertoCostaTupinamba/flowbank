// Package notifications atende avisos.
package notifications

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"flowbank/core/internal/appapi"
	"flowbank/core/internal/web"
)

// AppHandler tem as operações do cliente.
type AppHandler struct{}

// NewAppHandler é chamado uma vez, ao iniciar o processo. Um erro impede o início.
func NewAppHandler(_ *pgxpool.Pool) (AppHandler, error) { return AppHandler{}, nil }

func (AppHandler) ListNotifications(context.Context, appapi.ListNotificationsRequestObject) (appapi.ListNotificationsResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AppHandler) MarkNotificationRead(context.Context, appapi.MarkNotificationReadRequestObject) (appapi.MarkNotificationReadResponseObject, error) {
	return nil, web.ErrNotImplemented
}
