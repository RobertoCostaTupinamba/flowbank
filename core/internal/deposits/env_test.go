package deposits_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"flowbank/core/internal/appapi"
	appserver "flowbank/core/internal/appapi/server"
	"flowbank/core/internal/coretest"
	"flowbank/core/internal/deposits"
	"flowbank/core/internal/session"
	"flowbank/core/internal/web"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/platform/tlsconf"
	"flowbank/pkg/testkit"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// world é o core inteiro para um depósito: a API, a porta dos avisos e o provedor falso. Os laços só rodam com work.
type world struct {
	pg       *testkit.PG
	provider *coretest.Provider
	api      http.Handler
	client   *pgxpool.Pool // core_api
	worker   *pgxpool.Pool // core_worker
	addr     string        // a porta dos avisos
}

func start(t *testing.T) *world {
	t.Helper()
	w := &world{pg: testkit.Postgres(t, "core"), provider: coretest.FakeProvider(t)}
	coretest.Keys(t)
	// Sem consultas, a não ser que o teste as peça: quem credita é o aviso.
	for name, value := range map[string]string{"RETRY_BASE": "10ms", "PROVIDER_POLL_FAST": "1h", "PROVIDER_POLL_SLOW": "2h", "PROVIDER_URL": w.provider.URL} {
		t.Setenv(name, value)
	}
	w.client, w.worker = w.pg.Pool(t, db.Config{Role: "core_api", MaxConns: 20}), w.pg.Pool(t, db.Config{Role: "core_worker", MaxConns: 8})
	routes, err := appserver.New(w.client)
	must(t, err)
	w.api = web.Handler("app", routes, nil, w.client)

	webhook, err := deposits.WebhookHandler(w.worker)
	must(t, err)
	server := httptest.NewUnstartedServer(webhook)
	server.TLS, err = tlsconf.Server("core-worker")
	must(t, err)
	server.StartTLS()
	t.Cleanup(server.Close)
	w.addr = server.Listener.Addr().String()
	return w
}

// work roda os três laços até stop ou o fim do teste.
func work(t *testing.T, pool *pgxpool.Pool) (stop func()) {
	t.Helper()
	loops, err := deposits.Loops(pool, nil)
	must(t, err)
	if len(loops) != 3 {
		t.Fatalf("%d loops, want the charge, the webhooks and the query", len(loops))
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	ended := make(chan error, len(loops))
	for _, loop := range loops {
		go func() { ended <- loop.Run(ctx) }()
	}
	stopped := false
	stop = func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		for range loops {
			select {
			case err := <-ended:
				if !errors.Is(err, context.Canceled) {
					t.Errorf("a loop ended with %v", err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("a loop did not stop with its context")
			}
		}
	}
	t.Cleanup(stop)
	return stop
}

type person struct {
	id, wallet uuid.UUID
	cookie     *http.Cookie
}

func (w *world) person(t *testing.T) (p person) {
	t.Helper()
	p.id = coretest.Customer(t, w.pg).ID
	p.wallet = coretest.Wallet(t, w.pg, p.id)
	must(t, db.InTx(t.Context(), w.client, func(tx pgx.Tx) error {
		token, err := session.Create(t.Context(), tx, p.id, 0, "app", "full", false)
		p.cookie = session.Cookie("app", token)
		return err
	}))
	return p
}

type answer struct {
	status int
	header http.Header
	raw    string
	appapi.Deposit
	Problem struct {
		Code   string
		Fields map[string]string
	}
	List struct {
		Items      []appapi.Deposit
		NextCursor *string `json:"next_cursor"`
	}
}

func (w *world) call(t *testing.T, p person, method, path, key, body string) (a answer) {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), method, "/v1/deposits"+path, bytes.NewReader([]byte(body)))
	r.AddCookie(p.cookie)
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	w.api.ServeHTTP(recorder, r)
	a.status, a.header, a.raw = recorder.Code, recorder.Header(), recorder.Body.String()
	var into any = &a.Deposit
	switch {
	case a.status >= 400:
		into = &a.Problem
	case method == http.MethodGet && (path == "" || path[0] == '?'):
		into = &a.List
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), into); err != nil {
		t.Errorf("%s %s: %v in %s", method, path, err, a.raw)
	}
	return a
}

func (w *world) ask(t *testing.T, p person, key uuid.UUID, wallet uuid.UUID, cents int64) answer {
	t.Helper()
	return w.call(t, p, http.MethodPost, "", key.String(), fmt.Sprintf(`{"wallet_id":%q,"amount_cents":%d}`, wallet, cents))
}

// request pede um depósito, que fica 'requested' até um laço rodar.
func (w *world) request(t *testing.T, p person, cents int64) uuid.UUID {
	t.Helper()
	a := w.ask(t, p, uuid.New(), p.wallet, cents)
	if a.status != http.StatusAccepted {
		t.Fatalf("deposit: got %d %s", a.status, a.raw)
	}
	return a.Id
}

// charged pede um depósito e espera a cobrança. Os laços já estão rodando.
func (w *world) charged(t *testing.T, p person, cents int64) uuid.UUID {
	t.Helper()
	id := w.request(t, p, cents)
	w.until(t, id, "awaiting_payment")
	return id
}

func (w *world) send(t *testing.T, webhook coretest.Webhook) {
	t.Helper()
	if status, err := w.provider.Send(t, w.addr, webhook); err != nil || status != http.StatusNoContent {
		t.Fatalf("webhook: got %d, %v; want 204", status, err)
	}
}

func (w *world) text(t *testing.T, query string, args ...any) (value string) {
	t.Helper()
	if err := w.pg.Owner.QueryRow(t.Context(), query, args...).Scan(&value); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return value
}

func (w *world) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := w.pg.Owner.Exec(t.Context(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not after 15 s", what)
		}
	}
}

func (w *world) status(t *testing.T, deposit uuid.UUID) string {
	t.Helper()
	return w.text(t, "SELECT status FROM deposits WHERE id = $1", deposit)
}

func (w *world) until(t *testing.T, deposit uuid.UUID, status string) {
	t.Helper()
	eventually(t, "deposit "+status, func() bool { return w.status(t, deposit) == status })
}

// treated espera o aviso sair de 'pending'.
func (w *world) treated(t *testing.T, webhook coretest.Webhook, status string) {
	t.Helper()
	eventually(t, "webhook treated", func() bool {
		return w.text(t, "SELECT status FROM webhook_inbox WHERE webhook_id = $1", webhook.ID) != "pending"
	})
	if got := w.text(t, "SELECT status || ' ' || coalesce(last_error, '') FROM webhook_inbox WHERE webhook_id = $1", webhook.ID); len(got) < len(status) || got[:len(status)] != status {
		t.Errorf("webhook %s, want %s", got, status)
	}
}

// want confere juntos a situação, o movimento e o saldo da carteira do depósito: um não vale sem os outros.
func (w *world) want(t *testing.T, deposit uuid.UUID, status string, movements int, balance int64) {
	t.Helper()
	got := w.text(t, `
		SELECT concat_ws(' ', d.status, (SELECT count(*) FROM transactions WHERE deposit_id = d.id),
		                 (SELECT count(*) FROM ledger_entries e JOIN transactions t ON t.id = e.transaction_id WHERE t.deposit_id = d.id), a.balance_cents)
		  FROM deposits d JOIN accounts a ON a.id = d.wallet_id WHERE d.id = $1`, deposit)
	if want := fmt.Sprintf("%s %d %d %d", status, movements, 2*movements, balance); got != want {
		t.Errorf("status, transactions, entries and balance: got %s, want %s", got, want)
	}
	coretest.WantReconciled(t, w.pg)
}

func (w *world) freeze(t *testing.T, tx interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}, admin, wallet uuid.UUID) {
	t.Helper()
	var status string
	must(t, tx.QueryRow(t.Context(), `INSERT INTO admin_actions (kind, target_wallet_id, reason, requested_by, trace_id)
		VALUES ('freeze_wallet', $1, 'teste', $2, repeat('a', 32)) RETURNING status`, wallet, admin).Scan(&status))
}
