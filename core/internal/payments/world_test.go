package payments_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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
	// Para holdInsert. Sem ninguém segurando, não espera.
	w.exec(t, `CREATE FUNCTION hold_insert() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS
			$$ BEGIN PERFORM pg_advisory_xact_lock_shared(42, 0); RETURN NEW; END $$;
		CREATE TRIGGER hold_insert BEFORE INSERT ON transactions FOR EACH ROW EXECUTE FUNCTION hold_insert()`)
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

// transfer envia R$ cents com a chave dada.
func (a api) transfer(t *testing.T, who customer, key, from, to uuid.UUID, cents int64) response {
	t.Helper()
	return a.post(t, who, key.String(), order(from, to, cents, ""))
}

func order(from, to uuid.UUID, cents int64, rest string) string {
	return fmt.Sprintf(`{"source_wallet_id":%q,"destination_wallet_id":%q,"amount_cents":%d%s}`, from, to, cents, rest)
}

// post é o POST /transfers como veio. Erro de rede vira situação 0: serve fora da goroutine do teste.
func (a api) post(t *testing.T, who customer, key, body string) response {
	t.Helper()
	res, err := a.send(t, who, "POST", "/transfers", http.Header{"Idempotency-Key": {key}}, body)
	if err != nil {
		return response{body: []byte(err.Error())}
	}
	return res
}

// start faz o pedido em outra goroutine.
func start(fn func() response) <-chan response {
	result := make(chan response, 1)
	go func() { result <- fn() }()
	return result
}

// gate segura quem chegar a um ponto do banco, até release.
type gate struct {
	pg      *testkit.PG
	pid     uint32
	release func()
}

// holdWallet para as transferências desta carteira ao travar as contas, antes de qualquer decisão.
func (w *world) holdWallet(t *testing.T, wallet uuid.UUID) gate {
	t.Helper()
	return w.hold(t, "SELECT FROM accounts WHERE id = '"+wallet.String()+"' FOR UPDATE")
}

// holdInsert para as transferências ao gravar, com tudo já decidido.
func (w *world) holdInsert(t *testing.T) gate {
	t.Helper()
	return w.hold(t, "SELECT pg_advisory_xact_lock(42, 0)")
}

func (w *world) hold(t *testing.T, sql string) gate {
	t.Helper()
	tx, err := w.pg.Owner.Begin(t.Context())
	must(t, err)
	release := func() { _ = tx.Rollback(context.Background()) }
	t.Cleanup(release)
	_, err = tx.Exec(t.Context(), sql)
	must(t, err)
	return gate{w.pg, tx.Conn().PgConn().PID(), release}
}

// waitFor volta quando alguém estiver esperando pela conexão pid, e diz quem.
func waitFor(t *testing.T, pg *testkit.PG, pid uint32) (waiting uint32) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		waiting = scan[uint32](t, pg, "SELECT coalesce(min(pid), 0) FROM pg_stat_activity WHERE $1::int = ANY(pg_blocking_pids(pid))", pid)
		if waiting != 0 {
			return waiting
		}
	}
	t.Fatal("nobody came to wait")
	return 0
}

func (g gate) wait(t *testing.T) (waiting uint32) { t.Helper(); return waitFor(t, g.pg, g.pid) }

// wantRecorded confere quantas transações há com a chave.
func (w *world) wantRecorded(t *testing.T, key uuid.UUID, want int) {
	t.Helper()
	if got := scan[int](t, w.pg, "SELECT count(*) FROM transactions WHERE idempotency_key = $1", key); got != want {
		t.Errorf("%d transactions with the key, want %d", got, want)
	}
}
