package payments_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	appserver "flowbank/core/internal/appapi/server"
	"flowbank/core/internal/coretest"
	"flowbank/core/internal/session"
	"flowbank/core/internal/web"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/testkit"
)

// world é o banco e um core-api dentro do teste, com todas as camadas de web e o mesmo número de conexões do produto.
type world struct {
	pg   *testkit.PG
	pool *pgxpool.Pool
	api
}

// api é um core-api no ar, dentro do teste ou em um processo.
type api struct {
	url    string
	client *http.Client
}

func newWorld(t *testing.T, pg *testkit.PG) *world {
	t.Helper()
	w := &world{pg: pg, pool: pg.Pool(t, db.Config{Role: "core_api", MaxConns: 20})}
	coretest.Keys(t)
	routes, err := appserver.New(w.pool)
	must(t, err)
	server := httptest.NewServer(web.Handler("app", routes, nil, w.pool))
	t.Cleanup(server.Close)
	w.api = api{server.URL, server.Client()}
	return w
}

// process é um "core api" de verdade.
func process(c *coretest.Core) api { return api{c.URL, c.Client} }

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// customer é uma pessoa com a sessão aberta.
type customer struct {
	*coretest.Person
	cookie *http.Cookie
}

const never = -1 // nenhum código do aplicativo aceito na sessão

// customer cria a pessoa e a sessão dela. codeAge é há quanto tempo o último código foi aceito.
func (w *world) customer(t *testing.T, codeAge time.Duration, opts ...coretest.Option) customer {
	t.Helper()
	c := customer{Person: coretest.Customer(t, w.pg, opts...)}
	var token string
	must(t, pgx.BeginFunc(t.Context(), w.pg.Owner, func(tx pgx.Tx) (err error) {
		token, err = session.Create(t.Context(), tx, c.ID, 0, "app", "full", codeAge != never)
		return err
	}))
	c.cookie = session.Cookie("app", token)
	if codeAge > 0 {
		w.exec(t, "UPDATE sessions SET strong_auth_at = clock_timestamp() - $2::interval WHERE user_id = $1", c.ID, codeAge)
	}
	return c
}

func (w *world) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	_, err := w.pg.Owner.Exec(t.Context(), sql, args...)
	must(t, err)
}

func (w *world) wallet(t *testing.T, owner customer, cents int64) uuid.UUID {
	t.Helper()
	id := coretest.Wallet(t, w.pg, owner.ID)
	if cents > 0 {
		coretest.Fund(t, w.pg, id, cents)
	}
	return id
}

func scan[T any](t *testing.T, pg *testkit.PG, sql string, args ...any) (value T) {
	t.Helper()
	must(t, pg.Owner.QueryRow(t.Context(), sql, args...).Scan(&value))
	return value
}

func (w *world) wantBalance(t *testing.T, wallet uuid.UUID, want int64) {
	t.Helper()
	if got := scan[int64](t, w.pg, "SELECT balance_cents FROM accounts WHERE id = $1", wallet); got != want {
		t.Errorf("balance of %s is %d, want %d", wallet, got, want)
	}
}

type response struct {
	status int
	header http.Header
	body   []byte
}

// send não falha o teste: devolve o erro de rede, e pode ser chamada fora da goroutine dele.
func (a api) send(t *testing.T, who customer, method, path string, header http.Header, body string) (response, error) {
	r, err := http.NewRequestWithContext(t.Context(), method, a.url+"/v1"+path, bytes.NewBufferString(body))
	if err != nil {
		return response{}, err
	}
	for name, values := range header {
		r.Header[name] = values
	}
	r.Header.Set("Content-Type", "application/json")
	if who.cookie != nil {
		r.AddCookie(who.cookie)
	}
	res, err := a.client.Do(r)
	if err != nil {
		return response{}, err
	}
	defer func() { _ = res.Body.Close() }()
	content, err := io.ReadAll(res.Body)
	return response{res.StatusCode, res.Header, content}, err
}

func (a api) call(t *testing.T, who customer, method, path, body string) response {
	t.Helper()
	res, err := a.send(t, who, method, path, nil, body)
	must(t, err)
	return res
}

// decode exige a situação e lê o corpo.
func decode[T any](t *testing.T, res response, status int) (value T) {
	t.Helper()
	if res.status != status {
		t.Fatalf("got %d %s, want %d", res.status, res.body, status)
	}
	must(t, json.Unmarshal(res.body, &value))
	return value
}

type problem struct {
	Code          string
	Title         string
	Fields        map[string]string
	TransactionID uuid.UUID `json:"transaction_id"`
}

// wantProblem exige a situação, o código e exatamente estes campos.
func wantProblem(t *testing.T, what string, res response, status int, code string, fields ...string) (p problem) {
	t.Helper()
	if err := json.Unmarshal(res.body, &p); err != nil || res.status != status || p.Code != code || len(p.Fields) != len(fields) {
		t.Errorf("%s: got %d %s, want %d %s %v", what, res.status, res.body, status, code, fields)
		return p
	}
	for _, name := range fields {
		if p.Fields[name] == "" {
			t.Errorf("%s: no message for %s in %s", what, name, res.body)
		}
	}
	return p
}
