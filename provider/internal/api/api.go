// Package api atende a API interna do provedor, a de api/provider.openapi.yaml.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"flowbank/pkg/platform/process"
	"flowbank/provider/internal/providerapi"
)

// Os nomes nos certificados de cliente.
const (
	Worker = "core-worker-client" // cria e consulta
	Audit  = "audit-client"       // só consulta
)

const maxBody = 64 << 10

type problem struct {
	Title  string `json:"title"`
	Status int    `json:"status"`
	Code   string `json:"code"`
}

func (p problem) Error() string { return p.Code + ": " + p.Title }

var (
	errInvalidRequest = problem{"Não foi possível entender o pedido.", http.StatusBadRequest, "invalid_request"}
	errForbidden      = problem{"Este certificado não pode fazer isto.", http.StatusForbidden, "forbidden"}
	errNotFound       = problem{"Não encontrado.", http.StatusNotFound, "not_found"}
	errInternal       = problem{"Algo deu errado.", http.StatusInternalServerError, "internal_error"}
	// O contrato não tem um código próprio para isto.
	errNotImplemented = problem{"Esta operação ainda não está disponível.", http.StatusNotImplemented, "internal_error"}
)

func (p problem) write(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p) // só falha se a conexão caiu
}

// New devolve as rotas de /v1. A conexão precisa ter um certificado de cliente já conferido, de Worker ou de Audit.
func New() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { errNotFound.write(w) })
	invalid := func(w http.ResponseWriter, _ *http.Request, _ error) { errInvalidRequest.write(w) }
	strict := providerapi.NewStrictHandlerWithOptions(server{}, nil, providerapi.StrictHTTPServerOptions{
		RequestErrorHandlerFunc: invalid,
		ResponseErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			var p problem
			if !errors.As(err, &p) {
				slog.ErrorContext(r.Context(), "erro interno", "error", err)
				p = errInternal
			}
			p.write(w)
		},
	})
	providerapi.HandlerWithOptions(strict, providerapi.StdHTTPServerOptions{BaseURL: "/v1", BaseRouter: mux, ErrorHandlerFunc: invalid})
	return otelhttp.NewHandler(process.TimeLimit(authorize(otelhttp.RouteMiddleware(mux))), "http", otelhttp.WithRouteTracking())
}

// authorize deixa só Worker fazer o que não é consulta, e limita o corpo.
func authorize(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.TLS.PeerCertificates[0].Subject.CommonName != Worker {
			errForbidden.write(w)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		next.ServeHTTP(w, r)
	})
}

type server struct{}

func (server) ListCharges(context.Context, providerapi.ListChargesRequestObject) (providerapi.ListChargesResponseObject, error) {
	return nil, errNotImplemented
}

func (server) CreateCharge(context.Context, providerapi.CreateChargeRequestObject) (providerapi.CreateChargeResponseObject, error) {
	return nil, errNotImplemented
}

func (server) GetChargeByReference(context.Context, providerapi.GetChargeByReferenceRequestObject) (providerapi.GetChargeByReferenceResponseObject, error) {
	return nil, errNotImplemented
}
