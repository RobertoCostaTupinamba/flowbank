// Package server liga as operações do cliente às rotas do contrato.
package server

import (
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"flowbank/core/internal/administration"
	"flowbank/core/internal/appapi"
	"flowbank/core/internal/deposits"
	"flowbank/core/internal/identity"
	"flowbank/core/internal/notifications"
	"flowbank/core/internal/payments"
	"flowbank/core/internal/reporting"
	"flowbank/core/internal/reversals"
	"flowbank/core/internal/web"
)

// Um nome por módulo: dois tipos AppHandler incorporados teriam o mesmo nome de campo.
type (
	administrationHandler = administration.AppHandler
	depositsHandler       = deposits.AppHandler
	identityHandler       = identity.AppHandler
	notificationsHandler  = notifications.AppHandler
	paymentsHandler       = payments.AppHandler
	reportingHandler      = reporting.AppHandler
	reversalsHandler      = reversals.AppHandler
)

// Server junta os tratadores dos módulos. Uma operação sem dono não compila.
type Server struct {
	administrationHandler
	depositsHandler
	identityHandler
	notificationsHandler
	paymentsHandler
	reportingHandler
	reversalsHandler
}

var _ appapi.StrictServerInterface = Server{}

// New cria os tratadores e devolve as rotas de /v1, para web.Handler. Cada módulo lê os próprios segredos.
func New(pool *pgxpool.Pool) (http.Handler, error) {
	var s Server
	errs := make([]error, 7)
	s.administrationHandler, errs[0] = administration.NewAppHandler(pool)
	s.depositsHandler, errs[1] = deposits.NewAppHandler(pool)
	s.identityHandler, errs[2] = identity.NewAppHandler(pool)
	s.notificationsHandler, errs[3] = notifications.NewAppHandler(pool)
	s.paymentsHandler, errs[4] = payments.NewAppHandler(pool)
	s.reportingHandler, errs[5] = reporting.NewAppHandler(pool)
	s.reversalsHandler, errs[6] = reversals.NewAppHandler(pool)
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return routes(s), nil
}

func routes(s appapi.StrictServerInterface) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/", web.NotFound) // também o método errado, que sem isto daria um 405 em texto puro
	strict := appapi.NewStrictHandlerWithOptions(s, []appapi.StrictMiddlewareFunc{web.WriteCookies}, appapi.StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  web.WriteRequestError,
		ResponseErrorHandlerFunc: web.WriteError,
	})
	return appapi.HandlerWithOptions(strict, appapi.StdHTTPServerOptions{
		BaseURL: "/v1", BaseRouter: mux, ErrorHandlerFunc: web.WriteRequestError,
	})
}
