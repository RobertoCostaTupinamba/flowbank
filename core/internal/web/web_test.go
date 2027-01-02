package web_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"flowbank/core/internal/adminapi"
	adminserver "flowbank/core/internal/adminapi/server"
	"flowbank/core/internal/appapi"
	appserver "flowbank/core/internal/appapi/server"
	"flowbank/core/internal/coretest"
	"flowbank/core/internal/session"
	"flowbank/core/internal/session/sessiontest"
	"flowbank/core/internal/web"
	"flowbank/pkg/platform/db"
)

const (
	id       = "019b5170-0a00-7000-8000-000000000002"
	transfer = `{"source_wallet_id":"` + id + `","destination_wallet_id":"` + id + `","amount_cents":%s}`
)

var traceID = regexp.MustCompile(`^[0-9a-f]{32}$`)

type problem struct {
	Title, Code   string
	Status        int
	Fields        map[string]string
	TransactionID string `json:"transaction_id"`
	TraceID       string `json:"trace_id"`
}

// response é o que saiu para o cliente.
type response struct {
	Status int
	Header http.Header
	Body   string
}

func send(h http.Handler, method, path, body string, header http.Header, cookies ...*http.Cookie) response {
	r := httptest.NewRequestWithContext(context.Background(), method, "http://flowbank.localhost:18080"+path, strings.NewReader(body))
	for name, values := range header {
		r.Header[name] = values
	}
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	res := w.Result() // os cabeçalhos como estavam no WriteHeader
	defer func() { _ = res.Body.Close() }()
	return response{res.StatusCode, res.Header, w.Body.String()}
}

// wantProblem confere o que todo erro tem de ter, e devolve o corpo.
func wantProblem(t *testing.T, res response, status int, code string) (p problem) {
	t.Helper()
	body := res.Body
	if err := json.Unmarshal([]byte(body), &p); err != nil {
		t.Errorf("not JSON: %q", body)
		return p
	}
	if res.Status != status || p.Status != status || p.Code != code {
		t.Errorf("got %d %s, want %d %s", res.Status, body, status, code)
	}
	if p.Title == "" || !traceID.MatchString(p.TraceID) {
		t.Errorf("without a title or a trace_id: %s", body)
	}
	if got := res.Header.Get("Content-Type"); got != "application/problem+json" {
		t.Errorf("Content-Type = %q", got)
	}
	if got := res.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q", got)
	}
	if res.Header.Get("Content-Security-Policy") == "" || res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("no Content-Security-Policy or no nosniff: %v", res.Header)
	}
	return p
}

func apps(t *testing.T, d *sessiontest.DB) (app, admin http.Handler) {
	t.Helper()
	appPool, adminPool := d.Pool(t, "core_api"), d.Pool(t, "core_admin")
	appAPI, err := appserver.New(appPool)
	if err != nil {
		t.Fatal(err)
	}
	adminAPI, err := adminserver.New(adminPool)
	if err != nil {
		t.Fatal(err)
	}
	return web.Handler("app", appAPI, nil, appPool), web.Handler("admin", adminAPI, nil, adminPool)
}

// reached responde no lugar da operação, seja ela qual for, a tudo o que chegaria a ela.
func reached(_ func(context.Context, http.ResponseWriter, *http.Request, any) (any, error), operation string) func(context.Context, http.ResponseWriter, *http.Request, any) (any, error) {
	return func(_ context.Context, w http.ResponseWriter, _ *http.Request, _ any) (any, error) {
		w.Header().Set("Operation", operation)
		w.WriteHeader(http.StatusNoContent)
		return nil, nil
	}
}

// gates são os dois públicos com o código gerado de verdade e reached no lugar das operações: provam o que as
// camadas de cima deixam passar, sem depender do que cada operação faz.
func gates(t *testing.T, d *sessiontest.DB) (app, admin http.Handler) {
	t.Helper()
	appAPI := appapi.HandlerWithOptions(appapi.NewStrictHandlerWithOptions(nil, []appapi.StrictMiddlewareFunc{reached},
		appapi.StrictHTTPServerOptions{RequestErrorHandlerFunc: web.WriteRequestError, ResponseErrorHandlerFunc: web.WriteError}),
		appapi.StdHTTPServerOptions{BaseURL: "/v1", ErrorHandlerFunc: web.WriteRequestError})
	adminAPI := adminapi.HandlerWithOptions(adminapi.NewStrictHandlerWithOptions(nil, []adminapi.StrictMiddlewareFunc{reached},
		adminapi.StrictHTTPServerOptions{RequestErrorHandlerFunc: web.WriteRequestError, ResponseErrorHandlerFunc: web.WriteError}),
		adminapi.StdHTTPServerOptions{BaseURL: "/v1", ErrorHandlerFunc: web.WriteRequestError})
	return web.Handler("app", appAPI, nil, d.Pool(t, "core_api")), web.Handler("admin", adminAPI, nil, d.Pool(t, "core_admin"))
}

func wantReached(t *testing.T, res response, operation string) {
	t.Helper()
	if got := res.Header.Get("Operation"); res.Status != http.StatusNoContent || got != operation {
		t.Errorf("got %d %q %s, want the request to reach %s", res.Status, got, res.Body, operation)
	}
}

func TestRequests(t *testing.T) {
	d := sessiontest.Start(t)
	coretest.Keys(t)
	app, admin := apps(t, d)
	appGate, adminGate := gates(t, d)
	cookie, adminCookie := d.Login(t, "app", "full"), d.Login(t, "admin", "full")
	key := http.Header{"Idempotency-Key": {id}}
	full := fmt.Sprintf(transfer, "10")
	pad := func(n int) string { return full[:len(full)-1] + strings.Repeat(" ", n-len(full)) + "}" }

	for name, tc := range map[string]struct {
		h                  http.Handler
		method, path, body string
		header             http.Header
		status             int
		code, field        string
	}{
		"64 KiB and one byte":      {app, "POST", "/v1/transfers", pad(64<<10 + 1), key, 400, "invalid_request", ""},
		"not JSON":                 {app, "POST", "/v1/transfers", "amount=10", key, 400, "invalid_request", ""},
		"truncated JSON":           {app, "POST", "/v1/transfers", full[:len(full)-1], key, 400, "invalid_request", ""},
		"text after the object":    {app, "POST", "/v1/transfers", full + "x", key, 400, "invalid_request", ""},
		"two objects":              {app, "POST", "/v1/transfers", full + full, key, 400, "invalid_request", ""},
		"no body":                  {app, "POST", "/v1/transfers", "", key, 400, "invalid_request", ""},
		"null":                     {app, "POST", "/v1/transfers", "null", key, 400, "invalid_request", ""},
		"array":                    {app, "POST", "/v1/transfers", "[" + full + "]", key, 400, "invalid_request", ""},
		"malformed UUID in body":   {app, "POST", "/v1/transfers", strings.Replace(full, id, "x", 1), key, 400, "invalid_request", ""},
		"malformed UUID in path":   {app, "GET", "/v1/wallets/x", "", nil, 400, "invalid_request", ""},
		"malformed UUID in query":  {app, "GET", "/v1/transactions?wallet_id=x", "", nil, 400, "invalid_request", ""},
		"malformed key in query":   {app, "GET", "/v1/transactions?idempotency_key=x", "", nil, 400, "invalid_request", ""},
		"no Idempotency-Key":       {app, "POST", "/v1/transfers", full, nil, 400, "invalid_request", ""},
		"malformed key":            {app, "POST", "/v1/transfers", full, http.Header{"Idempotency-Key": {"x"}}, 400, "invalid_request", ""},
		"two keys":                 {app, "POST", "/v1/transfers", full, http.Header{"Idempotency-Key": {id, id}}, 400, "invalid_request", ""},
		"bad key before bad type":  {app, "POST", "/v1/transfers", fmt.Sprintf(transfer, `"10"`), nil, 400, "invalid_request", ""},
		"amount 10.5":              {app, "POST", "/v1/transfers", fmt.Sprintf(transfer, "10.5"), key, 422, "validation_failed", "amount_cents"},
		"amount 10.0":              {app, "POST", "/v1/transfers", fmt.Sprintf(transfer, "10.0"), key, 422, "validation_failed", "amount_cents"},
		"amount 1e3":               {app, "POST", "/v1/transfers", fmt.Sprintf(transfer, "1e3"), key, 422, "validation_failed", "amount_cents"},
		"amount as text":           {app, "POST", "/v1/transfers", fmt.Sprintf(transfer, `"10"`), key, 422, "validation_failed", "amount_cents"},
		"amount too big":           {app, "POST", "/v1/transfers", fmt.Sprintf(transfer, "9223372036854775808"), key, 422, "validation_failed", "amount_cents"},
		"name as number":           {app, "POST", "/v1/wallets", `{"name":1}`, nil, 422, "validation_failed", "name"},
		"limit=abc":                {app, "GET", "/v1/transactions?limit=abc", "", nil, 422, "validation_failed", "limit"},
		"limit=1.5":                {app, "GET", "/v1/transactions?limit=1.5", "", nil, 422, "validation_failed", "limit"},
		"date that does not exist": {app, "GET", "/v1/wallets/" + id + "/statement?from=2026-02-30", "", nil, 422, "validation_failed", "from"},
		"date without format":      {app, "GET", "/v1/wallets/" + id + "/statement?to=24/12/2026", "", nil, 422, "validation_failed", "to"},
		"two cursors":              {app, "GET", "/v1/transactions?cursor=a&cursor=b", "", nil, 422, "validation_failed", "cursor"},
		"unknown route":            {app, "GET", "/v1/nothing", "", nil, 404, "not_found", ""},
		"wrong method":             {app, "PATCH", "/v1/me", "{}", nil, 404, "not_found", ""},
		"admin limit=abc":          {admin, "GET", "/v1/deposits?limit=abc", "", nil, 422, "validation_failed", "limit"},
		"admin without q":          {admin, "GET", "/v1/customers", "", nil, 422, "validation_failed", "q"},
		"admin malformed UUID":     {admin, "GET", "/v1/customers/x", "", nil, 400, "invalid_request", ""},
		"admin limit as text":      {admin, "POST", "/v1/actions", `{"kind":"lower_limit","reason":"x","new_limit_cents":"10"}`, nil, 422, "validation_failed", "new_limit_cents"},
		"sign up is not for admin": {admin, "POST", "/v1/users", "{}", nil, 404, "not_found", ""},
	} {
		t.Run(name, func(t *testing.T) {
			p := wantProblem(t, send(tc.h, tc.method, tc.path, tc.body, tc.header, cookie, adminCookie), tc.status, tc.code)
			if tc.field == "" && len(p.Fields) != 0 || tc.field != "" && (len(p.Fields) != 1 || p.Fields[tc.field] == "") {
				t.Errorf("fields = %v, want %q", p.Fields, tc.field)
			}
		})
	}

	t.Run("what the refusals above are compared with", func(t *testing.T) {
		wantReached(t, send(appGate, "POST", "/v1/transfers", full, key, cookie), "CreateTransfer")
		wantReached(t, send(appGate, "POST", "/v1/transfers", pad(64<<10), key, cookie), "CreateTransfer")
		wantProblem(t, send(appGate, "POST", "/v1/transfers", pad(64<<10+1), key, cookie), 400, "invalid_request")
		wantReached(t, send(adminGate, "GET", "/v1/deposits", "", nil, adminCookie), "ListDeposits")
	})

	// A primeira que falhar responde: cross_origin, 401, 400.
	t.Run("order", func(t *testing.T) {
		foreign := http.Header{"Sec-Fetch-Site": {"cross-site"}}
		wantProblem(t, send(app, "POST", "/v1/transfers", "{", foreign), 403, "cross_origin")
		wantProblem(t, send(app, "POST", "/v1/transfers", "{", foreign, cookie), 403, "cross_origin")
		// Outra porta é outra origem: a aplicação do administrador não age na do cliente.
		wantProblem(t, send(app, "POST", "/v1/sessions", "{}", http.Header{"Origin": {"http://flowbank.localhost:18081"}}), 403, "cross_origin")
		wantProblem(t, send(app, "POST", "/v1/transfers", "{", nil), 401, "unauthenticated")
		wantProblem(t, send(app, "GET", "/v1/wallets/x", "", nil), 401, "unauthenticated")
		wantProblem(t, send(app, "GET", "/v1/nothing", "", nil), 401, "unauthenticated")
		wantProblem(t, send(app, "POST", "/v1/sessions", "{", nil), 400, "invalid_request")
		same := http.Header{"Sec-Fetch-Site": {"same-origin"}, "Origin": {"http://flowbank.localhost:18080"}}
		wantReached(t, send(appGate, "POST", "/v1/sessions", "{}", same), "Login")
	})

	t.Run("sessions", func(t *testing.T) {
		as := func(name, token string) *http.Cookie {
			return &http.Cookie{Name: name, Value: token} //nolint:gosec // é o que o navegador envia: só nome e valor
		}
		wantProblem(t, send(app, "GET", "/v1/me", "", nil, as("flowbank_app", "forged")), 401, "unauthenticated")
		// O token de um público, mesmo no cookie do outro, não abre nada.
		wantProblem(t, send(app, "GET", "/v1/me", "", nil, as("flowbank_app", adminCookie.Value)), 401, "unauthenticated")
		wantProblem(t, send(admin, "GET", "/v1/me", "", nil, as("flowbank_admin", cookie.Value)), 401, "unauthenticated")
		for audience, h := range map[string]http.Handler{"app": appGate, "admin": adminGate} {
			half := d.Login(t, audience, "password")
			wantProblem(t, send(h, "GET", "/v1/me", "", nil, half), 401, "unauthenticated")
			wantProblem(t, send(h, "POST", "/v1/sessions/current/step-up", "{}", nil, half), 401, "unauthenticated")
			wantProblem(t, send(h, "PUT", "/v1/me/password", "{}", nil, half), 401, "unauthenticated")
			wantReached(t, send(h, "POST", "/v1/sessions/current/second-factor", "{}", nil, half), "SubmitSecondFactor")
			wantReached(t, send(h, "DELETE", "/v1/sessions/current", "", nil, half), "Logout")
		}
	})

	// Só isenta do limite por IP: inválido, o login segue como se ele não existisse.
	t.Run("a broken known-browser cookie does not stop a login", func(t *testing.T) {
		wantReached(t, send(appGate, "POST", "/v1/sessions", "{}", http.Header{"Cookie": {"flowbank_app_browser=%zz"}}), "Login")
		wantReached(t, send(adminGate, "POST", "/v1/sessions", "{}", http.Header{"Cookie": {"flowbank_admin_browser=%zz; other=1"}}), "Login")
	})

	t.Run("handlers see the session", func(t *testing.T) {
		var got session.Session
		h := web.Handler("app", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got, _ = session.From(r.Context()) }), nil, d.Pool(t, "core_api"))
		if res := send(h, "GET", "/v1/me", "", nil, cookie); res.Status != 200 {
			t.Errorf("status %d", res.Status)
		}
		if got.UserID == uuid.Nil || got.Audience != "app" || got.Stage != "full" {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("ready", func(t *testing.T) {
		config := d.Pool(t, "core_api").Config()
		config.MaxConns = 1
		busy, err := pgxpool.NewWithConfig(t.Context(), config)
		if err != nil {
			t.Fatal(err)
		}
		defer busy.Close()
		conn, err := busy.Acquire(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Release()
		wantEmpty(t, web.Handler("app", nil, nil, busy), "/readyz", 200) // com o conjunto todo ocupado
	})

	t.Run("database down", func(t *testing.T) {
		pool := d.Pool(t, "core_api")
		h := web.Handler("app", nil, nil, pool)
		pool.Close()
		res := send(h, "GET", "/v1/me", "", nil, cookie)
		if got := res.Header.Get("Retry-After"); got != "1" {
			t.Errorf("Retry-After = %q, want 1", got)
		}
		wantProblem(t, res, 503, "temporarily_unavailable")
	})
}

func wantEmpty(t *testing.T, h http.Handler, path string, status int) {
	t.Helper()
	res := send(h, "GET", path, "", nil)
	if res.Status != status || res.Body != "" {
		t.Errorf("%s: got %d %q, want %d without a body", path, res.Status, res.Body, status)
	}
}

// Um banco que aceita a conexão e se cala.
func TestHealthWithoutADatabase(t *testing.T) {
	silent, err := net.Listen("tcp", "127.0.0.1:0") //nolint:noctx // só ocupa a porta
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = silent.Close() }()
	pool, err := pgxpool.New(t.Context(), "postgres://x@"+silent.Addr().String()+"/x?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	h := web.Handler("app", nil, nil, pool)
	wantEmpty(t, h, "/healthz", 200)
	start := time.Now()
	wantEmpty(t, h, "/readyz", 503)
	if took := time.Since(start); took < 900*time.Millisecond || took > 5*time.Second {
		t.Errorf("took %v, want about 1s", took) // o teto tem folga para máquina ocupada
	}
}

// open devolve um Handler em que POST /v1/sessions, que é pública, chama fn.
func open(fn http.HandlerFunc) http.Handler { return web.Handler("app", fn, nil, nil) }

func post(h http.Handler) response { return send(h, "POST", "/v1/sessions", "{}", nil) }

// captureLog junta o que o teste escreve no slog.Default.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var log bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &log
}

func TestErrors(t *testing.T) {
	log := captureLog(t)
	transaction := uuid.MustParse(id)
	const secret = "ana@example.com"
	for name, tc := range map[string]struct {
		err    error
		status int
		code   string
		retry  string
		logged bool
	}{
		"problem":            {web.Problem{Status: 422, Code: "insufficient_funds", Title: "Saldo insuficiente.", TransactionID: &transaction}, 422, "insufficient_funds", "", false},
		"wrapped problem":    {fmt.Errorf("x: %w", web.Problem{Status: 404, Code: "not_found", Title: "Não encontrado.", Fields: []web.Field{{Name: "wallet_id", Message: "Não existe."}}}), 404, "not_found", "", false},
		"rate limited":       {web.Problem{Status: 429, Code: "rate_limited", Title: "Espere.", RetryAfter: 1500 * time.Millisecond}, 429, "rate_limited", "2", false},
		"validation":         {web.Invalid(web.Field{Name: "a", Message: "A."}, web.Field{Name: "b", Message: "B."}), 422, "validation_failed", "", false},
		"stale session":      {fmt.Errorf("x: %w", session.ErrStale), 401, "unauthenticated", "", false},
		"unavailable":        {fmt.Errorf("x: %w", db.ErrUnavailable), 503, "temporarily_unavailable", "1", true},
		"deadline":           {context.DeadlineExceeded, 503, "temporarily_unavailable", "1", true},
		"statement timeout":  {&pgconn.PgError{Code: "57014", Message: "timeout"}, 503, "temporarily_unavailable", "1", true},
		"defect":             {errors.New("boom"), 500, "internal_error", "", true},
		"value in class 22":  {&pgconn.PgError{Code: "22P02", Message: "invalid input: " + secret}, 500, "internal_error", "", true},
		"value in parameter": {errors.New("failed to encode args[0]: " + secret), 500, "internal_error", "", true},
		"value in COPY":      {&pgconn.PgError{Code: "57014", Message: "COPY from stdin failed: unable to encode " + secret}, 503, "temporarily_unavailable", "1", true},
	} {
		t.Run(name, func(t *testing.T) {
			log.Reset()
			res := post(open(func(w http.ResponseWriter, r *http.Request) { web.WriteError(w, r, tc.err) }))
			if got := res.Header.Get("Retry-After"); got != tc.retry {
				t.Errorf("Retry-After = %q, want %q", got, tc.retry)
			}
			p := wantProblem(t, res, tc.status, tc.code)
			if name == "problem" && p.TransactionID != id {
				t.Errorf("transaction_id = %q", p.TransactionID)
			}
			if name == "wrapped problem" && p.Fields["wallet_id"] != "Não existe." || name == "validation" && len(p.Fields) != 2 {
				t.Errorf("fields = %v", p.Fields)
			}
			if tc.logged != (log.Len() > 0) || strings.Contains(log.String()+fmt.Sprint(p), secret) || strings.Contains(fmt.Sprint(p), "boom") {
				t.Errorf("logged %q for %+v", log, p)
			}
		})
	}
}

func TestPanic(t *testing.T) {
	log := captureLog(t)
	provider := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider())
	t.Cleanup(func() { otel.SetTracerProvider(provider) })
	res := post(open(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, session.Cookie("app", "x"))
		w.WriteHeader(200)
		_, _ = io.WriteString(w, "half an answer")
		panic(errors.New("boom"))
	}))
	if len(res.Header["Set-Cookie"]) != 0 {
		t.Error("an error set a cookie")
	}
	p := wantProblem(t, res, 500, "internal_error")
	if strings.Contains(fmt.Sprint(p), "boom") {
		t.Errorf("the answer tells the cause: %+v", p)
	}
	if text := log.String(); strings.Contains(text, "boom") || !strings.Contains(text, "*errors.errorString") || !strings.Contains(text, "web_test.go:") || strings.Contains(text, "goroutine") {
		t.Errorf("the log has %s, want the type and the place, without the value", text)
	}
}

func TestDeadline(t *testing.T) {
	captureLog(t)
	for name, wait := range map[string]func(ctx context.Context, release chan struct{}){
		"handler that stops":   func(ctx context.Context, _ chan struct{}) { <-ctx.Done() },
		"handler that ignores": func(_ context.Context, release chan struct{}) { <-release },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				release := make(chan struct{})
				start := time.Now()
				res := post(open(func(w http.ResponseWriter, r *http.Request) {
					wait(r.Context(), release)
					web.WriteError(w, r, r.Context().Err())
				}))
				if took := time.Since(start); took != 10*time.Second {
					t.Errorf("answered in %v, want 10s", took)
				}
				if got := res.Header.Get("Retry-After"); got != "1" {
					t.Errorf("Retry-After = %q, want 1", got)
				}
				wantProblem(t, res, 503, "temporarily_unavailable")
				close(release)
				synctest.Wait()
			})
		})
	}
}

// Quem fecha a aba no meio do pedido não é lentidão nossa.
func TestClientGone(t *testing.T) {
	log := captureLog(t)
	ctx, leave := context.WithCancel(t.Context())
	r := httptest.NewRequestWithContext(ctx, "POST", "/v1/sessions", strings.NewReader("{}"))
	open(func(_ http.ResponseWriter, r *http.Request) {
		leave()
		<-r.Context().Done()
		time.Sleep(50 * time.Millisecond) // o TimeoutHandler responde antes de o tratador terminar
	}).ServeHTTP(httptest.NewRecorder(), r)
	if log.Len() != 0 {
		t.Errorf("logged %s", log)
	}
}

// Só o pedido abandonado cala, e só pelo erro do próprio abandono: o que é falha nossa sai mesmo se a pessoa já foi embora.
func TestClientGoneIsNotAFailure(t *testing.T) {
	log := captureLog(t)
	canceled := fmt.Errorf("x: %w", context.Canceled)
	for name, tc := range map[string]struct {
		gone   bool
		err    error
		logged bool
	}{
		"gone":                    {true, canceled, false},
		"gone, during a query":    {true, errors.Join(context.Canceled, errors.New("conn closed")), false},
		"gone, database down":     {true, fmt.Errorf("x: %w", db.ErrUnavailable), true},
		"gone, our deadline":      {true, context.DeadlineExceeded, true},
		"gone, defect":            {true, errors.New("boom"), true},
		"present, canceled by us": {false, canceled, true},
		"present, database down":  {false, fmt.Errorf("x: %w", db.ErrUnavailable), true},
		"present, our deadline":   {false, context.DeadlineExceeded, true},
	} {
		t.Run(name, func(t *testing.T) {
			log.Reset()
			ctx, leave := context.WithCancel(t.Context())
			defer leave()
			if tc.gone {
				leave()
			}
			w := httptest.NewRecorder()
			web.WriteError(w, httptest.NewRequestWithContext(ctx, "GET", "/v1/me", nil), tc.err)
			if logged := log.Len() > 0; logged != tc.logged {
				t.Errorf("logged %q, want it logged: %v", log, tc.logged)
			}
			if w.Code < 500 {
				t.Errorf("answered %d", w.Code)
			}
		})
	}
}

func TestClientIP(t *testing.T) {
	for remote, want := range map[string]string{
		"192.0.2.7:1000":               "192.0.2.7",
		"192.0.2.7:2000":               "192.0.2.7",
		"[::ffff:192.0.2.7]:1000":      "192.0.2.7",
		"[2001:DB8:0:0:0:0:0:1]:1000":  "2001:db8::1",
		"[2001:db8::1]:2000":           "2001:db8::1",
		"[fe80::1%en0]:1000":           "fe80::1",
		"[::ffff:192.0.2.7%eth0]:1000": "192.0.2.7",
	} {
		r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/sessions", strings.NewReader("{}"))
		r.RemoteAddr = remote
		r.Header.Set("X-Forwarded-For", "203.0.113.9")
		got := "not called"
		open(func(_ http.ResponseWriter, r *http.Request) { got = web.ClientIP(r.Context()) }).ServeHTTP(httptest.NewRecorder(), r)
		if got != want {
			t.Errorf("%s: got %q, want %q", remote, got, want)
		}
	}
}

type deadlineRecorder struct {
	*httptest.ResponseRecorder
	read time.Time
}

func (w *deadlineRecorder) SetReadDeadline(t time.Time) error { w.read = t; return nil }

// Com pouca folga, em uma máquina carregada os dois prazos vencem juntos: o pedido parece abandonado por quem chamou, e
// o aviso de lentidão some.
func TestReadDeadlineLeavesRoomForTheAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
		r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/sessions", strings.NewReader("{}"))
		open(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }).ServeHTTP(w, r)
		if room := time.Until(w.read) - 10*time.Second; room != time.Second {
			t.Errorf("the body has %v more than the answer, want 1s", room)
		}
	})
}

// Só um servidor de verdade espera o resto do corpo antes de mandar a resposta.
func TestSlowClients(t *testing.T) {
	log := captureLog(t)
	const each = 5 // clientes por caso: sem folga entre os dois prazos, só parte dos pedidos sairia errada
	causes := make(chan error, 2*each)
	files := fstest.MapFS{"big.js": {Data: bytes.Repeat([]byte("//\n"), 8<<20)}} // não cabe no que o sistema guarda da conexão
	server := httptest.NewServer(web.Handler("app", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery == "slow" {
			<-r.Context().Done()
			causes <- r.Context().Err()
			return
		}
		w.WriteHeader(204)
	}), files, nil))
	const head = " HTTP/1.1\r\nHost: flowbank.localhost\r\nContent-Length: "
	const whole, partial = head + "2\r\n\r\n{}", head + "10\r\n\r\n{"
	var clients sync.WaitGroup
	for name, tc := range map[string]struct {
		send   string
		after  time.Duration
		status int
		again  bool // depois do prazo do primeiro pedido, a mesma conexão ainda serve
	}{
		"body never ends":           {"POST /v1/sessions" + partial, 10 * time.Second, 503, false},
		"body never ends, no login": {"POST /v1/transfers" + partial, 10 * time.Second, 401, false},
		"slow handler":              {"POST /v1/sessions?slow" + whole, 10 * time.Second, 503, false},
		"slow handler, no body":     {"POST /v1/sessions?slow" + head + "0\r\n\r\n", 10 * time.Second, 503, false},
		"reused after the deadline": {"POST /v1/sessions" + whole, 0, 204, true},
		"reused after a refusal":    {"POST /v1/transfers" + whole, 0, 401, true},
	} {
		for range each {
			clients.Go(func() {
				conn, err := net.Dial("tcp", server.Listener.Addr().String()) //nolint:noctx // o prazo vem logo abaixo
				if err != nil {
					t.Error(err)
					return
				}
				defer func() { _ = conn.Close() }()
				answers := bufio.NewReader(conn)
				ask := func() {
					start := time.Now()
					_ = conn.SetDeadline(start.Add(tc.after + 4*time.Second))
					_, _ = io.WriteString(conn, tc.send)
					res, err := http.ReadResponse(answers, nil)
					if err != nil {
						t.Errorf("%s: %v", name, err)
						return
					}
					_, _ = io.Copy(io.Discard, res.Body)
					_ = res.Body.Close()
					if took := time.Since(start); res.StatusCode != tc.status || took < tc.after {
						t.Errorf("%s: got %d in %v, want %d in %v", name, res.StatusCode, took, tc.status, tc.after)
					}
				}
				ask()
				if tc.again {
					time.Sleep(11500 * time.Millisecond)
					ask()
				}
			})
		}
	}
	clients.Go(func() { // quem baixa um arquivo devagar passa do prazo sem estragar a conexão
		conn, err := net.Dial("tcp", server.Listener.Addr().String()) //nolint:noctx // o prazo vem logo abaixo
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = conn.Close() }()
		_ = conn.SetDeadline(time.Now().Add(14 * time.Second))
		answers := bufio.NewReader(conn)
		for _, request := range []string{"GET /big.js" + head + "0\r\n\r\n", "POST /v1/sessions" + whole} {
			_, _ = io.WriteString(conn, request)
			if strings.HasPrefix(request, "GET") {
				time.Sleep(11500 * time.Millisecond)
			}
			res, err := http.ReadResponse(answers, nil)
			if err != nil {
				t.Errorf("slow download: %v", err)
				return
			}
			_, err = io.Copy(io.Discard, res.Body)
			_ = res.Body.Close()
			if err != nil || res.StatusCode >= 300 {
				t.Errorf("slow download: %.20q got %d, %v", request, res.StatusCode, err)
			}
		}
	})
	clients.Wait()
	server.Close() // espera os tratadores
	for range 2 * each {
		if err := <-causes; !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("a slow handler saw %v, want the deadline", err)
		}
	}
	if n := strings.Count(log.String(), "sem resposta em 10s"); n != 3*each {
		t.Errorf("%d warnings about the deadline, want %d: %s", n, 3*each, log)
	}
}

func TestBrowserHeaders(t *testing.T) {
	h := web.Handler("app", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }),
		fstest.MapFS{"index.html": {Data: []byte("<p>")}}, nil)
	const policy = "default-src 'self'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'"
	for path, method := range map[string]string{"/": "GET", "/v1/sessions": "POST", "/healthz": "GET", "/readyz": "GET"} {
		header := send(h, method, path, "", nil).Header
		if got := header.Get("Content-Security-Policy"); got != policy {
			t.Errorf("%s: Content-Security-Policy = %q", path, got)
		}
		if got := header.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s: X-Content-Type-Options = %q", path, got)
		}
	}
	if got := post(h).Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q", got)
	}
}

func TestStatic(t *testing.T) {
	h := web.Handler("app", nil, fstest.MapFS{
		"index.html":       {Data: []byte("<!doctype html>app")},
		"assets/main.js":   {Data: []byte("main()")},
		"assets/style.css": {Data: []byte("a{}")},
	}, nil)
	for path, tc := range map[string]struct{ kind, body string }{
		"/":               {"text/html; charset=utf-8", "<!doctype html>app"},
		"/wallets/" + id:  {"text/html; charset=utf-8", "<!doctype html>app"}, // rota da aplicação, não arquivo
		"/assets":         {"text/html; charset=utf-8", "<!doctype html>app"}, // nunca a lista da pasta
		"/assets/main.js": {"text/javascript; charset=utf-8", "main()"},
	} {
		res := send(h, "GET", path, "", nil)
		if res.Status != 200 || res.Header.Get("Content-Type") != tc.kind || res.Body != tc.body {
			t.Errorf("%s: %d %s %q", path, res.Status, res.Header.Get("Content-Type"), res.Body)
		}
	}
	// Um arquivo que falta não pode virar HTML com status 200, nem a API virar a aplicação.
	for method, path := range map[string]string{"GET": "/assets/old.js", "POST": "/"} {
		if res := send(h, method, path, "", nil); res.Status != 404 || res.Header.Get("Content-Type") != "application/problem+json" {
			t.Errorf("%s %s: %d %s", method, path, res.Status, res.Header.Get("Content-Type"))
		}
	}
	if res := send(web.Handler("app", nil, nil, nil), "GET", "/", "", nil); res.Status != 404 {
		t.Errorf("without files: %d", res.Status)
	}
}

// Só o documento do admin não pode ser guardado; os arquivos com hash e o app do cliente seguem como estavam.
func TestStaticCache(t *testing.T) {
	files := fstest.MapFS{"index.html": {Data: []byte("app")}, "assets/main.js": {Data: []byte("main()")}}
	for _, tc := range []struct{ audience, path, want string }{
		{"admin", "/", "no-store"},
		{"admin", "/clientes/" + id, "no-store"},
		{"admin", "/assets/main.js", "no-cache"},
		{"app", "/", "no-cache"},
		{"app", "/assets/main.js", "no-cache"},
	} {
		res := send(web.Handler(tc.audience, nil, files, nil), "GET", tc.path, "", nil)
		if got := res.Header.Get("Cache-Control"); res.Status != 200 || got != tc.want {
			t.Errorf("%s %s: %d %q, want %q", tc.audience, tc.path, res.Status, got, tc.want)
		}
	}
}

// O ServeMux mandaria um redirecionamento em HTML, e o ServeFileFS, um 400 em texto puro.
func TestUncleanPaths(t *testing.T) {
	h := web.Handler("app", http.NotFoundHandler(), fstest.MapFS{"index.html": {Data: []byte("app")}}, nil)
	for _, path := range []string{"/v1", "/v1//me", "/v1/../x", "/v1/./me", "//", "/assets/../x", "/..%2f..%2fetc%2fpasswd", "/..%5cx"} {
		t.Run(path, func(t *testing.T) { wantProblem(t, send(h, "GET", path, "", nil), 404, "not_found") })
	}
}

func TestTraces(t *testing.T) {
	exporter, provider := tracetest.NewInMemoryExporter(), otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter)))
	propagator := otel.GetTextMapPropagator()
	otel.SetTextMapPropagator(propagation.TraceContext{}) // como em telemetry.Start
	t.Cleanup(func() { otel.SetTracerProvider(provider); otel.SetTextMapPropagator(propagator) })
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/sessions", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") != "ana@example.com" {
			t.Errorf("the handler got %q", r.URL.RawQuery)
		}
		web.WriteError(w, r, web.ErrNotImplemented)
	})
	const foreign = "4bf92f3577b34da6a3ce929d0e0e4736"
	header := http.Header{"Traceparent": {"00-" + foreign + "-00f067aa0ba902b7-01"}}
	p := wantProblem(t, send(web.Handler("app", mux, nil, nil), "POST", "/v1/sessions?q=ana@example.com", "{}", header), 501, "internal_error")
	wantEmpty(t, web.Handler("app", nil, nil, nil), "/healthz", 200)
	spans := exporter.GetSpans()
	if len(spans) != 1 || spans[0].Name != "POST /v1/sessions" || spans[0].SpanContext.TraceID().String() != p.TraceID {
		t.Fatalf("got %d spans, want the one with trace_id %s: %+v", len(spans), p.TraceID, spans)
	}
	// Quem escolhe o trace_id é o servidor, e a busca por e-mail não vai para o trace.
	if p.TraceID == foreign || strings.Contains(fmt.Sprintf("%+v", spans), "ana") {
		t.Errorf("trace %+v", spans)
	}
}

func TestCookies(t *testing.T) {
	d := []*http.Cookie{session.Cookie("app", "a"), session.Cookie("admin", "b")}
	answer := func(status int, err error) response {
		return post(open(func(w http.ResponseWriter, r *http.Request) {
			strict := web.WriteCookies(func(ctx context.Context, _ http.ResponseWriter, _ *http.Request, _ any) (any, error) {
				for _, c := range d {
					web.AddCookie(ctx, c)
				}
				return nil, err
			}, "")
			if _, err := strict(r.Context(), w, r, nil); err != nil {
				web.WriteError(w, r, err)
				return
			}
			w.WriteHeader(status)
		}))
	}
	for _, status := range []int{200, 204} {
		got := answer(status, nil).Header["Set-Cookie"]
		if len(got) != 2 || !strings.HasPrefix(got[0], "flowbank_app=a;") || !strings.HasPrefix(got[1], "flowbank_admin=b;") {
			t.Errorf("%d: %q", status, got)
		}
	}
	// Um erro devolvido como erro, ou como uma das respostas de erro geradas.
	for name, res := range map[string]response{"error": answer(0, pgx.ErrNoRows), "typed answer": answer(401, nil)} {
		if got := res.Header["Set-Cookie"]; len(got) != 0 || res.Status < 400 {
			t.Errorf("%s: %d %q", name, res.Status, got)
		}
	}
}
