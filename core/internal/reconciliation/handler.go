// Package reconciliation atende a situação do sistema.
package reconciliation

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"flowbank/core/internal/adminapi"
	"flowbank/core/internal/web"
)

// AdminHandler tem as operações do administrador.
type AdminHandler struct{}

// NewAdminHandler é chamado uma vez, ao iniciar o processo. Um erro impede o início.
func NewAdminHandler(_ *pgxpool.Pool) (AdminHandler, error) { return AdminHandler{}, nil }

func (AdminHandler) GetSystemStatus(context.Context, adminapi.GetSystemStatusRequestObject) (adminapi.GetSystemStatusResponseObject, error) {
	return nil, web.ErrNotImplemented
}
