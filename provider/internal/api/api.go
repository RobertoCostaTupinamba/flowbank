// Package api atende a API interna do provedor, a de api/provider.openapi.yaml.
package api

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"flowbank/pkg/platform/process"
	"flowbank/pkg/platform/telemetry"
	"flowbank/provider/internal/charges"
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
	errConflict       = problem{"Esta referência já tem uma cobrança de outro valor.", http.StatusConflict, "reference_conflict"}
)

func (p problem) write(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p) // só falha se a conexão caiu
}

// New devolve as rotas de /v1. A conexão precisa ter um certificado de cliente já conferido, de Worker ou de Audit.
func New(store charges.Store, key ed25519.PrivateKey, pageURL string, ttl time.Duration) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { errNotFound.write(w) })
	invalid := func(w http.ResponseWriter, _ *http.Request, _ error) { errInvalidRequest.write(w) }
	strict := providerapi.NewStrictHandlerWithOptions(server{store, key, pageURL, ttl}, nil, providerapi.StrictHTTPServerOptions{
		RequestErrorHandlerFunc: invalid,
		ResponseErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			var p problem
			if !errors.As(err, &p) {
				slog.ErrorContext(r.Context(), "erro interno", "error", telemetry.SafeText(err))
				p = errInternal
			}
			p.write(w)
		},
	})
	providerapi.HandlerWithOptions(strict, providerapi.StdHTTPServerOptions{BaseURL: "/v1", BaseRouter: mux, ErrorHandlerFunc: invalid})
	return otelhttp.NewHandler(process.TimeLimit(authorize(otelhttp.RouteMiddleware(mux))), "http", otelhttp.WithRouteTracking())
}

// authorize deixa só Worker fazer o que não é consulta, e limita e confere o corpo.
func authorize(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.TLS.PeerCertificates[0].Subject.CommonName != Worker {
			errForbidden.write(w)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		// O código gerado lê só o primeiro valor: o corpo é lido inteiro antes, e tem de ser um JSON só, dentro do limite.
		if r.Method == http.MethodPost {
			content, err := io.ReadAll(r.Body)
			if err != nil || !json.Valid(content) {
				errInvalidRequest.write(w)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(content))
		}
		next.ServeHTTP(w, r)
	})
}

// O maior valor de uma cobrança, o do contrato.
const maxAmount = 1_000_000

type server struct {
	store   charges.Store
	key     ed25519.PrivateKey // calcula o endereço de pagamento
	pageURL string
	ttl     time.Duration
}

func (s server) ListCharges(ctx context.Context, r providerapi.ListChargesRequestObject) (providerapi.ListChargesResponseObject, error) {
	var cursor string
	if r.Params.Cursor != nil {
		cursor = *r.Params.Cursor
	}
	found, next, err := s.store.Paid(ctx, r.Params.SettledFrom, cursor)
	if errors.Is(err, charges.ErrCursor) {
		return nil, errInvalidRequest
	}
	if err != nil {
		return nil, err
	}
	response := providerapi.ListCharges200JSONResponse{Items: make([]providerapi.Charge, len(found))}
	for i, c := range found {
		response.Items[i] = body(c)
	}
	if next != "" {
		response.NextCursor = &next
	}
	return response, nil
}

func (s server) CreateCharge(ctx context.Context, r providerapi.CreateChargeRequestObject) (providerapi.CreateChargeResponseObject, error) {
	asked := r.Body
	if asked.Reference == uuid.Nil || asked.AmountCents < 1 || asked.AmountCents > maxAmount {
		return nil, errInvalidRequest
	}
	token := charges.Token(s.key, asked.Reference)
	c, err := s.store.Create(ctx, asked.Reference, asked.AmountCents, token, s.ttl)
	if errors.Is(err, charges.ErrConflict) {
		return nil, errConflict
	}
	if err != nil {
		return nil, err
	}
	b := body(c)
	return providerapi.CreateCharge200JSONResponse{Id: b.Id, Reference: b.Reference, AmountCents: b.AmountCents,
		Status: providerapi.CreatedChargeStatus(b.Status), SettledAt: b.SettledAt, PaymentUrl: s.pageURL + "/pay/" + token}, nil
}

func (s server) GetChargeByReference(ctx context.Context, r providerapi.GetChargeByReferenceRequestObject) (providerapi.GetChargeByReferenceResponseObject, error) {
	c, err := s.store.ByReference(ctx, r.Reference)
	if errors.Is(err, charges.ErrNotFound) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, err
	}
	return providerapi.GetChargeByReference200JSONResponse(body(c)), nil
}

func body(c charges.Charge) providerapi.Charge {
	b := providerapi.Charge{Id: c.ID, Reference: c.Reference, AmountCents: c.AmountCents, Status: providerapi.ChargeStatus(c.Status)}
	if !c.SettledAt.IsZero() {
		b.SettledAt = &c.SettledAt
	}
	return b
}
