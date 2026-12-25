// Package reporting atende histórico, extrato e dashboard.
package reporting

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

func (AppHandler) ListTransactions(context.Context, appapi.ListTransactionsRequestObject) (appapi.ListTransactionsResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AppHandler) GetTransaction(context.Context, appapi.GetTransactionRequestObject) (appapi.GetTransactionResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AppHandler) GetStatement(context.Context, appapi.GetStatementRequestObject) (appapi.GetStatementResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AppHandler) GetDashboard(context.Context, appapi.GetDashboardRequestObject) (appapi.GetDashboardResponseObject, error) {
	return nil, web.ErrNotImplemented
}
