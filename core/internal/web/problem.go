// Package web é a camada HTTP dos dois processos do core que atendem pessoas: ordem das verificações, tradução de
// erros, cookies, prazo, cabeçalhos do navegador, arquivos da aplicação e saúde.
package web

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"flowbank/core/internal/adminapi"
	"flowbank/core/internal/appapi"
	"flowbank/core/internal/session"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/platform/telemetry"
)

// Problem é um erro que a pessoa pode ver. Um tratador o devolve como error; qualquer outro erro vira 500 ou 503.
type Problem struct {
	Status        int
	Code          string // um dos códigos do contrato; é por ele que o cliente decide
	Title         string // em português, pronto para exibir
	TransactionID *uuid.UUID
	Fields        []Field
	RetryAfter    time.Duration // em segundos inteiros, para cima; 0 não envia o cabeçalho
}

// Field é um campo recusado e a mensagem dele.
type Field struct{ Name, Message string }

func (p Problem) Error() string { return p.Code + ": " + p.Title }

// ErrNotImplemented responde pelas operações que ainda não existem. O contrato não tem um código próprio para isto.
var ErrNotImplemented = Problem{Status: http.StatusNotImplemented, Code: "internal_error", Title: "Esta operação ainda não está disponível."}

// Usados por mais de um módulo.
var (
	// ErrNotFound: não existe ou é de outra pessoa, sem dizer qual dos dois.
	ErrNotFound = Problem{Status: http.StatusNotFound, Code: "not_found", Title: "Não encontrado."}
	// ErrStepUpRequired: falta um código do aplicativo dos últimos 5 minutos.
	ErrStepUpRequired = Problem{Status: http.StatusForbidden, Code: "step_up_required", Title: "Digite o código do aplicativo para continuar."}
)

var (
	errInvalidRequest  = Problem{Status: http.StatusBadRequest, Code: "invalid_request", Title: "Não foi possível entender o pedido."}
	errUnauthenticated = Problem{Status: http.StatusUnauthorized, Code: "unauthenticated", Title: "Entre na sua conta para continuar."}
	errCrossOrigin     = Problem{Status: http.StatusForbidden, Code: "cross_origin", Title: "Pedido recusado: veio de outro site."}
	errInternal        = Problem{Status: http.StatusInternalServerError, Code: "internal_error",
		Title: "Algo deu errado. Não sabemos se a operação foi concluída; confira antes de tentar de novo."}
	errUnavailable = Problem{Status: http.StatusServiceUnavailable, Code: "temporarily_unavailable", RetryAfter: time.Second,
		Title: "Serviço indisponível no momento. Não sabemos se a operação foi concluída; tente de novo."}
)

// Invalid é o 422 validation_failed, com todos os campos fora da regra de uma vez.
func Invalid(fields ...Field) Problem {
	return Problem{Status: http.StatusUnprocessableEntity, Code: "validation_failed", Title: "Confira os campos indicados.", Fields: fields}
}

// NotFoundIn é o ErrNotFound de depósito e transferência: fields são os campos das carteiras que não foram achadas.
func NotFoundIn(fields ...string) Problem {
	p := ErrNotFound
	for _, name := range fields {
		p.Fields = append(p.Fields, Field{name, "Carteira não encontrada."})
	}
	return p
}

// WriteError responde com o Problem que houver em err. Sessão que deixou de valer é 401, banco fora ou prazo esgotado
// é 503, e o resto é 500. A causa dos dois últimos vai só para o log, menos a do pedido que quem chamou abandonou.
func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	var p Problem
	switch {
	case errors.As(err, &p):
	case errors.Is(err, session.ErrStale):
		p = errUnauthenticated
	case unavailable(err):
		p = errUnavailable
		if errors.Is(err, context.Canceled) && errors.Is(r.Context().Err(), context.Canceled) {
			break // quem chamou foi embora: ninguém vê a resposta, e não é falha nossa
		}
		slog.WarnContext(r.Context(), "serviço indisponível", "error", telemetry.SafeText(err))
	default:
		p = errInternal
		slog.ErrorContext(r.Context(), "erro interno", "error", telemetry.SafeText(err))
	}
	p.write(w, r)
}

// WriteRequestError responde ao que o código gerado não conseguiu ler. É 400 só em três casos: corpo que não é um
// objeto JSON, UUID malformado e Idempotency-Key ausente ou malformada. O resto é 422.
func WriteRequestError(w http.ResponseWriter, r *http.Request, err error) {
	p := errInvalidRequest
	if name := wrongField(err); name != "" {
		p = Invalid(Field{name, "Ausente ou em formato inválido."})
	}
	p.write(w, r)
}

func wrongField(err error) (name string) {
	var (
		wrongType    *json.UnmarshalTypeError
		appFormat    *appapi.InvalidParamFormatError
		adminFormat  *adminapi.InvalidParamFormatError
		appMissing   *appapi.RequiredParamError
		adminMissing *adminapi.RequiredParamError
	)
	switch {
	case errors.As(err, &wrongType):
		return wrongType.Field // vazio quando o corpo não é um objeto
	case errors.As(err, &appFormat):
		name = appFormat.ParamName
	case errors.As(err, &adminFormat):
		name = adminFormat.ParamName
	case errors.As(err, &appMissing):
		name = appMissing.ParamName
	case errors.As(err, &adminMissing):
		name = adminMissing.ParamName
	}
	if strings.HasSuffix(name, "_id") || name == "idempotency_key" || name == "Idempotency-Key" { // os que são UUID
		return ""
	}
	return name
}

// NotFound responde 404 a uma rota ou arquivo que não existe.
func NotFound(w http.ResponseWriter, r *http.Request) { ErrNotFound.write(w, r) }

func (p Problem) write(w http.ResponseWriter, r *http.Request) {
	body := struct {
		Title         string            `json:"title"`
		Status        int               `json:"status"`
		Code          string            `json:"code"`
		Fields        map[string]string `json:"fields,omitempty"`
		TransactionID *uuid.UUID        `json:"transaction_id,omitempty"`
		TraceID       string            `json:"trace_id"`
	}{p.Title, p.Status, p.Code, map[string]string{}, p.TransactionID, telemetry.TraceID(r.Context())}
	for _, f := range p.Fields {
		body.Fields[f.Name] = f.Message
	}
	h := w.Header()
	h.Set("Content-Type", "application/problem+json")
	h.Set("Cache-Control", "no-store")
	if p.RetryAfter > 0 {
		h.Set("Retry-After", strconv.FormatInt(int64((p.RetryAfter+time.Second-1)/time.Second), 10))
	}
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(body) // só falha se a conexão caiu
}

// unavailable reconhece também os erros de quem consulta o banco sem db.InTx.
func unavailable(err error) bool {
	var connect *pgconn.ConnectError
	var pg *pgconn.PgError
	return errors.Is(err, db.ErrUnavailable) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) ||
		errors.As(err, &connect) || errors.As(err, &pg) && (pg.Code == "25P03" || // transação parada por tempo demais
		strings.HasPrefix(pg.Code, "08") || strings.HasPrefix(pg.Code, "53") || strings.HasPrefix(pg.Code, "57"))
}
