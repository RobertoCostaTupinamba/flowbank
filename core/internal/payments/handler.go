// Package payments atende carteiras e transferências.
package payments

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

func (AppHandler) ListWallets(context.Context, appapi.ListWalletsRequestObject) (appapi.ListWalletsResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AppHandler) CreateWallet(context.Context, appapi.CreateWalletRequestObject) (appapi.CreateWalletResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AppHandler) GetWallet(context.Context, appapi.GetWalletRequestObject) (appapi.GetWalletResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AppHandler) GetRecipient(context.Context, appapi.GetRecipientRequestObject) (appapi.GetRecipientResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AppHandler) CreateTransfer(context.Context, appapi.CreateTransferRequestObject) (appapi.CreateTransferResponseObject, error) {
	return nil, web.ErrNotImplemented
}
