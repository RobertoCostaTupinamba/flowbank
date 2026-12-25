// Package deposits atende pedidos de depósito.
package deposits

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

func (AppHandler) ListDeposits(context.Context, appapi.ListDepositsRequestObject) (appapi.ListDepositsResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AppHandler) CreateDeposit(context.Context, appapi.CreateDepositRequestObject) (appapi.CreateDepositResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AppHandler) GetDeposit(context.Context, appapi.GetDepositRequestObject) (appapi.GetDepositResponseObject, error) {
	return nil, web.ErrNotImplemented
}
