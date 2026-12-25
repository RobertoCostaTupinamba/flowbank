// Package server liga as operações do administrador às rotas do contrato.
package server

import (
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"flowbank/core/internal/adminapi"
	"flowbank/core/internal/administration"
	"flowbank/core/internal/identity"
	"flowbank/core/internal/reconciliation"
	"flowbank/core/internal/reversals"
	"flowbank/core/internal/web"
)

// Um nome por módulo: dois tipos AdminHandler incorporados teriam o mesmo nome de campo.
type (
	administrationHandler = administration.AdminHandler
	identityHandler       = identity.AdminHandler
	reconciliationHandler = reconciliation.AdminHandler
	reversalsHandler      = reversals.AdminHandler
)

// Server junta os tratadores dos módulos. Uma operação sem dono não compila.
type Server struct {
	administrationHandler
	identityHandler
	reconciliationHandler
	reversalsHandler
}

var _ adminapi.StrictServerInterface = Server{}

// New cria os tratadores e devolve as rotas de /v1, para web.Handler. Cada módulo lê os próprios segredos.
func New(pool *pgxpool.Pool) (http.Handler, error) {
	var s Server
	errs := make([]error, 4)
	s.administrationHandler, errs[0] = administration.NewAdminHandler(pool)
	s.identityHandler, errs[1] = identity.NewAdminHandler(pool)
	s.reconciliationHandler, errs[2] = reconciliation.NewAdminHandler(pool)
	s.reversalsHandler, errs[3] = reversals.NewAdminHandler(pool)
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return routes(s), nil
}

func routes(s adminapi.StrictServerInterface) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/", web.NotFound) // também o método errado, que sem isto daria um 405 em texto puro
	strict := adminapi.NewStrictHandlerWithOptions(s, []adminapi.StrictMiddlewareFunc{web.WriteCookies}, adminapi.StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  web.WriteRequestError,
		ResponseErrorHandlerFunc: web.WriteError,
	})
	return adminapi.HandlerWithOptions(strict, adminapi.StdHTTPServerOptions{
		BaseURL: "/v1", BaseRouter: mux, ErrorHandlerFunc: web.WriteRequestError,
	})
}
