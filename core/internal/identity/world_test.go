package identity_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	adminserver "flowbank/core/internal/adminapi/server"
	appserver "flowbank/core/internal/appapi/server"
	"flowbank/core/internal/coretest"
	"flowbank/core/internal/session"
	"flowbank/core/internal/web"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/testkit"
)

const anotherPassword = "um segredo bem comprido" //nolint:gosec // só dos testes

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// world são os dois processos web, com as camadas e os papéis de verdade, sobre um banco.
type world struct {
	*testkit.PG
	pool    map[string]*pgxpool.Pool // por público
	handler map[string]http.Handler
}

func start(t *testing.T) *world {
	t.Helper()
	return startSlow(t, 0) // o limite do produto
}

// startSlow é start com outro limite de tempo por comando no core-api.
func startSlow(t *testing.T, statement time.Duration) *world {
	t.Helper()
	pg := testkit.Postgres(t, "core")
	w := &world{PG: pg, handler: map[string]http.Handler{}, pool: map[string]*pgxpool.Pool{
		"app": pg.Pool(t, db.Config{Role: "core_api", MaxConns: 20, StatementTimeout: statement}), "admin": pg.Pool(t, db.Config{Role: "core_admin", MaxConns: 10})}}
	coretest.Keys(t)
	app, err := appserver.New(w.pool["app"])
	must(t, err)
	admin, err := adminserver.New(w.pool["admin"])
	must(t, err)
	w.handler["app"] = web.Handler("app", app, nil, w.pool["app"])
	w.handler["admin"] = web.Handler("admin", admin, nil, w.pool["admin"])
	return w
}

func one[T any](t *testing.T, w *world, sql string, args ...any) (value T) {
	t.Helper()
	if err := w.Owner.QueryRow(t.Context(), sql, args...).Scan(&value); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return value
}

func (w *world) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := w.Owner.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func (w *world) sessions(t *testing.T, who uuid.UUID) int {
	t.Helper()
	return one[int](t, w, "SELECT count(*) FROM sessions WHERE user_id = $1", who)
}

// failures soma os contadores cuja chave termina em who.
func (w *world) failures(t *testing.T, who string) int {
	t.Helper()
	return one[int](t, w, "SELECT coalesce(sum(failures), 0) FROM auth_counters WHERE bucket LIKE '%:' || $1", who)
}

// events conta os eventos de segurança desta ação sobre a pessoa; uuid.Nil é um e-mail sem conta.
func (w *world) events(t *testing.T, action string, who uuid.UUID) int {
	t.Helper()
	return one[int](t, w, `SELECT count(*) FROM outbox_events WHERE type = 'core.security.recorded.v1' AND data->>'action' = $1
		AND data->'details' = '{}' AND data->>'subject_user_id' IS NOT DISTINCT FROM nullif($2, $3)`, action, who.String(), uuid.Nil.String())
}

// actors devolve quem fez cada um desses eventos, sem repetir; "" é ninguém conhecido.
func (w *world) actors(t *testing.T, action string, who uuid.UUID) string {
	t.Helper()
	return one[string](t, w, `SELECT coalesce(string_agg(DISTINCT coalesce(data->>'actor_user_id', ''), ' '), 'no event')
		FROM outbox_events WHERE data->>'action' = $1 AND data->>'subject_user_id' = $2`, action, who.String())
}

// refuseCommits faz o banco recusar, com 40001, os próximos n COMMITs que criarem uma sessão ou trocarem o token dela.
func (w *world) refuseCommits(t *testing.T, n int) {
	t.Helper()
	w.exec(t, fmt.Sprintf(`CREATE SEQUENCE refusals;
		CREATE FUNCTION refuse_commit() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER AS $$
		BEGIN
			IF nextval('public.refusals') <= %d THEN RAISE EXCEPTION 'refused' USING ERRCODE = '40001'; END IF;
			RETURN NULL;
		END $$;
		CREATE CONSTRAINT TRIGGER refuse_commit AFTER INSERT OR UPDATE OF token_hash ON sessions
			DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION refuse_commit()`, n))
	t.Cleanup(func() {
		if _, err := w.Owner.Exec(context.WithoutCancel(t.Context()), "DROP FUNCTION refuse_commit CASCADE; DROP SEQUENCE refusals"); err != nil {
			t.Error(err)
		}
	})
}

// waitForLocks espera n transações presas em uma trava. É o que prova que os pedidos se cruzaram.
func (w *world) waitForLocks(t *testing.T, n int) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		if one[int](t, w, "SELECT count(DISTINCT pid) FROM pg_locks WHERE NOT granted") >= n {
			return
		}
	}
	t.Fatalf("fewer than %d transactions are waiting", n)
}

// waitBehind espera n transações presas atrás da conexão holder, direto ou atrás de outra que espera por ela.
func (w *world) waitBehind(t *testing.T, holder uint32, n int) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(3 * time.Millisecond) {
		if w.behind(t, holder) >= n {
			return
		}
	}
	t.Errorf("fewer than %d transactions are waiting", n)
}

func (w *world) behind(t *testing.T, holder uint32) int {
	t.Helper()
	return one[int](t, w, `WITH RECURSIVE waiting AS (
			SELECT pid FROM pg_stat_activity WHERE $1::int = ANY (pg_blocking_pids(pid))
			UNION SELECT a.pid FROM pg_stat_activity a JOIN waiting ON waiting.pid = ANY (pg_blocking_pids(a.pid)))
		SELECT count(*) FROM waiting`, holder)
}

// hold prende a linha da pessoa enquanto work roda e só a solta quando n transações esperam por ela.
func (w *world) hold(t *testing.T, who uuid.UUID, n int, work func()) {
	t.Helper()
	w.holdWhile(t, who, func(holder uint32) { w.waitBehind(t, holder, n) }, work)
}

// holdWhile prende a linha da pessoa até wait voltar, com work rodando. holder é a conexão que a prende.
func (w *world) holdWhile(t *testing.T, who uuid.UUID, wait func(holder uint32), work func()) {
	t.Helper()
	tx, err := w.Owner.Begin(t.Context())
	must(t, err)
	_, err = tx.Exec(t.Context(), "SELECT FROM users WHERE id = $1 FOR UPDATE", who)
	must(t, err)
	released := make(chan struct{})
	go func() {
		defer close(released)
		defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
		wait(tx.Conn().PgConn().PID())
	}()
	work()
	<-released
}

// park segura quem for conferir a senha de email vindo de ip: ele já leu a senha gravada e para ao somar a tentativa.
// waiting espera ele chegar lá, e release o solta.
func (w *world) park(t *testing.T, audience, ip, email string) (waiting, release func()) {
	t.Helper()
	tx, err := w.Owner.Begin(t.Context())
	must(t, err)
	_, err = tx.Exec(t.Context(), "INSERT INTO auth_counters (audience, bucket) VALUES ($1, 'login_ip_email:' || $2)", audience, ip+" "+email)
	must(t, err)
	release = sync.OnceFunc(func() { _ = tx.Rollback(context.Background()) })
	t.Cleanup(release)
	return func() { w.waitBehind(t, tx.Conn().PgConn().PID(), 1) }, release
}

// fullSession abre a sessão completa que só o código do aplicativo daria, com o código aceito há age.
func (w *world) fullSession(t *testing.T, b *browser, who uuid.UUID, age time.Duration) {
	t.Helper()
	var token string
	must(t, db.InTx(t.Context(), w.pool[b.audience], func(tx pgx.Tx) (err error) {
		token, err = session.Create(t.Context(), tx, who, one[int32](t, w, "SELECT browser_epoch FROM users WHERE id = $1", who), b.audience, "full", true)
		return err
	}))
	w.exec(t, "UPDATE sessions SET strong_auth_at = clock_timestamp() - $2::interval WHERE user_id = $1", who, age)
	b.set("flowbank_"+b.audience, token)
}

// browser guarda e manda os cookies como um navegador de verdade: caminho, prazo e Secure.
type browser struct {
	h            http.Handler
	audience, ip string
	jar          *cookiejar.Jar
}

func (w *world) browser(t *testing.T, audience, ip string) *browser {
	t.Helper()
	jar, err := cookiejar.New(nil)
	must(t, err)
	return &browser{w.handler[audience], audience, ip, jar}
}

type answer struct {
	status  int
	code    string // do Problem
	fields  map[string]any
	body    map[string]any
	header  http.Header
	cookies map[string]*http.Cookie // os Set-Cookie
	raw     string
}

func (b *browser) url(path string) *url.URL {
	return &url.URL{Scheme: "https", Host: b.audience + ".localhost", Path: path}
}

func (b *browser) set(name, value string) {
	path := "/"
	if strings.HasSuffix(name, "_browser") {
		path = "/v1/sessions"
	}
	b.jar.SetCookies(b.url(path), []*http.Cookie{{Name: name, Value: value, Path: path, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode}})
}

// cookie devolve o valor que o navegador mandaria no login.
func (b *browser) cookie(name string) string {
	for _, c := range b.jar.Cookies(b.url("/v1/sessions")) {
		if c.Name == name {
			return c.Value
		}
	}
	return ""
}

func (b *browser) do(t *testing.T, method, path string, body any) answer {
	t.Helper()
	return b.send(t, method, path, "", body)
}

// send é do com a chave de idempotência.
func (b *browser) send(t *testing.T, method, path, key string, body any) answer {
	t.Helper()
	var sent bytes.Buffer
	if body != nil {
		must(t, json.NewEncoder(&sent).Encode(body))
	}
	u := b.url("/v1" + path)
	r := httptest.NewRequestWithContext(t.Context(), method, u.String(), &sent)
	r.RemoteAddr = b.ip + ":50000"
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	for _, c := range b.jar.Cookies(u) {
		r.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	b.h.ServeHTTP(rec, r)
	res := rec.Result()
	defer func() { _ = res.Body.Close() }()
	a := answer{status: res.StatusCode, header: res.Header, cookies: map[string]*http.Cookie{}, raw: rec.Body.String()}
	if a.raw != "" {
		must(t, json.Unmarshal(rec.Body.Bytes(), &a.body))
	}
	a.code, _ = a.body["code"].(string)
	a.fields, _ = a.body["fields"].(map[string]any)
	for _, c := range res.Cookies() {
		a.cookies[c.Name] = c
	}
	b.jar.SetCookies(u, res.Cookies())
	return a
}

type fields map[string]any

func (b *browser) login(t *testing.T, email, password string) answer {
	t.Helper()
	return b.do(t, http.MethodPost, "/sessions", fields{"email": email, "password": password})
}

func (b *browser) changePassword(t *testing.T, current, next string) answer {
	t.Helper()
	return b.do(t, http.MethodPut, "/me/password", fields{"current_password": current, "new_password": next})
}

// want confere a situação e, em um erro, o código, e que nenhum cookie saiu com ele.
func (a answer) want(t *testing.T, status int, code string) answer {
	t.Helper()
	if a.status != status || a.code != code {
		t.Fatalf("got %d %q, want %d %q: %s", a.status, a.code, status, code, a.raw)
	}
	if status >= 400 && len(a.cookies) != 0 {
		t.Errorf("a refusal set cookies: %v", a.header["Set-Cookie"])
	}
	if status == http.StatusTooManyRequests && a.header.Get("Retry-After") == "" {
		t.Error("429 without Retry-After")
	}
	return a
}

// alive diz se a sessão do navegador ainda vale, completa.
func (b *browser) alive(t *testing.T) bool {
	t.Helper()
	return b.do(t, http.MethodGet, "/me", nil).status == http.StatusOK
}

// lanes devolve como rodar subtestes, 4 de cada vez, cada um com dois endereços só dele, e como esperar por todos.
func lanes(t *testing.T) (run func(name string, test func(t *testing.T, here, away string)), wait func()) {
	t.Helper()
	var all sync.WaitGroup
	free, n := make(chan struct{}, 4), 0
	return func(name string, test func(t *testing.T, here, away string)) {
		n++
		here, away := fmt.Sprintf("10.12.1.%d", n), fmt.Sprintf("10.12.2.%d", n)
		free <- struct{}{}
		all.Go(func() {
			defer func() { <-free }()
			t.Run(name, func(t *testing.T) { test(t, here, away) })
		})
	}, all.Wait
}

// together faz n chamadas ao mesmo tempo.
func together(n int, call func(i int)) {
	var all sync.WaitGroup
	gate := make(chan struct{})
	for i := range n {
		all.Go(func() { <-gate; call(i) })
	}
	close(gate)
	all.Wait()
}
