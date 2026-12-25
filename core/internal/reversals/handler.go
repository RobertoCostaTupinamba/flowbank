// Package reversals atende pedidos de estorno.
package reversals

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"flowbank/core/internal/adminapi"
	"flowbank/core/internal/appapi"
	"flowbank/core/internal/web"
)

// AppHandler tem as operações do cliente.
type AppHandler struct{}

// NewAppHandler é chamado uma vez, ao iniciar o processo. Um erro impede o início.
func NewAppHandler(_ *pgxpool.Pool) (AppHandler, error) { return AppHandler{}, nil }

func (AppHandler) RequestReversal(context.Context, appapi.RequestReversalRequestObject) (appapi.RequestReversalResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AppHandler) ListReversalRequests(context.Context, appapi.ListReversalRequestsRequestObject) (appapi.ListReversalRequestsResponseObject, error) {
	return nil, web.ErrNotImplemented
}

// AdminHandler tem as operações do administrador.
type AdminHandler struct{}

// NewAdminHandler é chamado uma vez, ao iniciar o processo. Um erro impede o início.
func NewAdminHandler(_ *pgxpool.Pool) (AdminHandler, error) { return AdminHandler{}, nil }

func (AdminHandler) ListReversalRequests(context.Context, adminapi.ListReversalRequestsRequestObject) (adminapi.ListReversalRequestsResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AdminHandler) ApproveReversal(context.Context, adminapi.ApproveReversalRequestObject) (adminapi.ApproveReversalResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AdminHandler) DenyReversal(context.Context, adminapi.DenyReversalRequestObject) (adminapi.DenyReversalResponseObject, error) {
	return nil, web.ErrNotImplemented
}
