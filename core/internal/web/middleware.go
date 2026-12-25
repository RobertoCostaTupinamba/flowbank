package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"runtime/debug"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	semconv "go.opentelemetry.io/otel/semconv/v1.40.0"
	"go.opentelemetry.io/otel/trace"

	"flowbank/core/internal/session"
	"flowbank/pkg/platform/db"
)

const (
	requestTimeout = 10 * time.Second
	maxBody        = 64 << 10
	contentPolicy  = "default-src 'self'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'"
)

// Handler atende um público, "app" ou "admin": a API em /v1/, a saúde e, no resto, a aplicação em static, que pode
// ser nil. api é o que server.New devolve. As verificações da API seguem a ordem do contrato: cross_origin, 401,
// 400 e só então as do tratador.
func Handler(audience string, api http.Handler, static fs.FS, pool *pgxpool.Pool) http.Handler {
	crossOrigin := http.NewCrossOriginProtection()
	crossOrigin.SetDenyHandler(http.HandlerFunc(errCrossOrigin.write))
	limited := http.TimeoutHandler(logPanic(authenticate(audience, pool, readBody(otelhttp.RouteMiddleware(api)))), requestTimeout, "")

	mux := http.NewServeMux()
	// Quem chama está fora do sistema: o trace_id é sempre nosso.
	mux.Handle("/v1/", otelhttp.NewHandler(finish(crossOrigin.Handler(limited)), "http", otelhttp.WithRouteTracking(),
		otelhttp.WithPublicEndpointFn(func(*http.Request) bool { return true })))
	mux.HandleFunc("GET /healthz", Healthz)
	mux.HandleFunc("GET /readyz", Readyz(pool))
	mux.Handle("/", serveStatic(static))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", contentPolicy)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.ContentLength != 0 {
			// O servidor só manda a resposta depois de ler o corpo, e por isso a leitura também tem prazo. Vence logo
			// depois do outro, para o motivo ser sempre o mesmo, e o servidor o desfaz no fim do corpo. Sem corpo,
			// ficaria valendo e cancelaria o pedido.
			_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(requestTimeout + 100*time.Millisecond))
		}
		if !canonical(r.URL.EscapedPath()) {
			NotFound(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// canonical diz se o ServeMux atenderia o caminho como está. Os outros ele redireciona, com uma página HTML.
func canonical(p string) bool {
	clean := path.Clean("/" + p)
	if clean != "/" && strings.HasSuffix(p, "/") {
		clean += "/"
	}
	return p == clean && p != "/v1"
}

// finish cuida da resposta depois que o tratador terminou, entrou em pânico ou perdeu o prazo.
func finish(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		trace.SpanFromContext(r.Context()).SetAttributes(semconv.URLQuery("")) // a busca do administrador leva e-mail
		w.Header().Set("Cache-Control", "no-store")
		defer func() {
			if recover() != nil { // logPanic já registrou; o TimeoutHandler descartou o que o tratador escreveu
				errInternal.write(w, r)
			}
		}()
		next.ServeHTTP(&response{ResponseWriter: w, r: r}, r)
	})
}

// response troca o HTML do TimeoutHandler por problem+json e não deixa sair cookie em resposta de erro.
type response struct {
	http.ResponseWriter
	r        *http.Request
	timedOut bool
}

func (w *response) WriteHeader(status int) {
	if status >= 400 {
		w.Header().Del("Set-Cookie")
	}
	if status == http.StatusServiceUnavailable && w.Header().Get("Content-Type") == "" { // só o TimeoutHandler não diz o tipo
		w.timedOut = true
		if w.r.Context().Err() != nil { // quem chamou foi embora: ninguém vê a resposta, e não é lentidão
			errUnavailable.write(w.ResponseWriter, w.r)
			return
		}
		WriteError(w.ResponseWriter, w.r, fmt.Errorf("%w: requisição sem resposta em %v", db.ErrUnavailable, requestTimeout))
		return
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *response) Write(b []byte) (int, error) {
	if w.timedOut {
		return len(b), nil
	}
	return w.ResponseWriter.Write(b)
}

// logPanic registra a causa e a pilha, que o TimeoutHandler perde ao repassar o pânico.
func logPanic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if p := recover(); p != nil {
				slog.ErrorContext(r.Context(), "pânico no tratador", "error", logText(fmt.Errorf("%v", p)), "stack", string(debug.Stack()))
				panic(p)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// authenticate exige sessão completa em tudo, menos nas rotas listadas aqui.
func authenticate(audience string, pool *pgxpool.Pool, next http.Handler) http.Handler {
	public := map[string]bool{"POST /v1/sessions": true, "POST /v1/users": audience == "app"}
	withoutSecondFactor := map[string]bool{"POST /v1/sessions/current/second-factor": true, "DELETE /v1/sessions/current": true}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route := r.Method + " " + r.URL.Path
		if public[route] {
			next.ServeHTTP(w, r)
			return
		}
		cookie, err := r.Cookie(session.CookieName(audience))
		if err != nil {
			errUnauthenticated.write(w, r)
			return
		}
		s, err := session.Authenticate(r.Context(), pool, audience, cookie.Value)
		if err == nil && s.Stage != "full" && !withoutSecondFactor[route] {
			err = errUnauthenticated
		}
		if err != nil {
			WriteError(w, r, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(session.NewContext(r.Context(), s)))
	})
}

// readBody lê o corpo inteiro e só deixa passar vazio ou um objeto JSON. O código gerado aceitaria null e ignoraria
// o que viesse depois do objeto.
func readBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil || len(body) > 0 && (!json.Valid(body) || bytes.TrimLeft(body, " \t\r\n")[0] != '{') {
			errInvalidRequest.write(w, r)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		next.ServeHTTP(w, r)
	})
}

type cookiesKey struct{}

// AddCookie guarda um cookie para a resposta, que só sai se ela não for um erro. O código gerado escreveria um só
// Set-Cookie, por isso as respostas deixam SetCookie vazio. Chame depois do COMMIT: a função de db.InTx pode repetir.
func AddCookie(ctx context.Context, c *http.Cookie) {
	cookies := ctx.Value(cookiesKey{}).(*[]*http.Cookie) //nolint:errcheck // fora de WriteCookies o cookie se perderia calado
	*cookies = append(*cookies, c)
}

// WriteCookies é o StrictMiddleware que escreve os cookies de AddCookie antes do corpo. server.New já o liga.
func WriteCookies(next func(context.Context, http.ResponseWriter, *http.Request, any) (any, error), _ string) func(context.Context, http.ResponseWriter, *http.Request, any) (any, error) {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
		var cookies []*http.Cookie
		response, err := next(context.WithValue(ctx, cookiesKey{}, &cookies), w, r, request)
		for _, c := range cookies {
			http.SetCookie(w, c)
		}
		return response, err
	}
}
