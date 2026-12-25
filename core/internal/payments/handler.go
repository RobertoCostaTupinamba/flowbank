// Package payments atende carteiras e transferências.
package payments

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"flowbank/core/internal/appapi"
	"flowbank/core/internal/web"
)

// AppHandler tem as operações do cliente.
type AppHandler struct{ pool *pgxpool.Pool }

// NewAppHandler é chamado uma vez, ao iniciar o processo. Um erro impede o início.
func NewAppHandler(pool *pgxpool.Pool) (AppHandler, error) { return AppHandler{pool}, nil }

func (AppHandler) CreateTransfer(context.Context, appapi.CreateTransferRequestObject) (appapi.CreateTransferResponseObject, error) {
	return nil, web.ErrNotImplemented
}
