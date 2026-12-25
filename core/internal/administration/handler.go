// Package administration atende clientes, atos de administrador, alertas e o limite que a própria pessoa baixa.
package administration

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

func (AppHandler) LowerDailyLimit(context.Context, appapi.LowerDailyLimitRequestObject) (appapi.LowerDailyLimitResponseObject, error) {
	return nil, web.ErrNotImplemented
}

// AdminHandler tem as operações do administrador.
type AdminHandler struct{}

// NewAdminHandler é chamado uma vez, ao iniciar o processo. Um erro impede o início.
func NewAdminHandler(_ *pgxpool.Pool) (AdminHandler, error) { return AdminHandler{}, nil }

func (AdminHandler) FindCustomer(context.Context, adminapi.FindCustomerRequestObject) (adminapi.FindCustomerResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AdminHandler) GetCustomer(context.Context, adminapi.GetCustomerRequestObject) (adminapi.GetCustomerResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AdminHandler) ListCustomerTransactions(context.Context, adminapi.ListCustomerTransactionsRequestObject) (adminapi.ListCustomerTransactionsResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AdminHandler) ListDeposits(context.Context, adminapi.ListDepositsRequestObject) (adminapi.ListDepositsResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AdminHandler) ListActions(context.Context, adminapi.ListActionsRequestObject) (adminapi.ListActionsResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AdminHandler) CreateAction(context.Context, adminapi.CreateActionRequestObject) (adminapi.CreateActionResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AdminHandler) ConfirmAction(context.Context, adminapi.ConfirmActionRequestObject) (adminapi.ConfirmActionResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AdminHandler) DenyAction(context.Context, adminapi.DenyActionRequestObject) (adminapi.DenyActionResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AdminHandler) ListAlerts(context.Context, adminapi.ListAlertsRequestObject) (adminapi.ListAlertsResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AdminHandler) ResolveAlert(context.Context, adminapi.ResolveAlertRequestObject) (adminapi.ResolveAlertResponseObject, error) {
	return nil, web.ErrNotImplemented
}
