package notifications_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"flowbank/core/internal/appapi"
	appserver "flowbank/core/internal/appapi/server"
	"flowbank/core/internal/coretest"
	"flowbank/core/internal/messaging"
	"flowbank/core/internal/notifications"
	"flowbank/core/internal/session"
	"flowbank/core/internal/web"
	"flowbank/pkg/messages"
	"flowbank/pkg/platform/bus"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/testkit"
)

// world é o banco, o broker, o publicador e o leitor de avisos, todos reais. Os fatos entram direto no banco, e os
// gatilhos criam os eventos.
type world struct {
	t                      *testing.T
	pg                     *testkit.PG
	broker                 *testkit.Broker
	ana, bia               *coretest.Person
	adm, adm2              *coretest.Person
	anaWallet, anaOther    uuid.UUID
	biaWallet, caioUnaware uuid.UUID // a de quem nunca recebe nada
}

func start(t *testing.T) *world {
	t.Helper()
	t.Setenv("RETRY_BASE", "10ms")
	pg := testkit.Postgres(t, "core")
	broker := testkit.NATS(t)
	w := &world{t: t, pg: pg, broker: broker,
		ana: coretest.Customer(t, pg), bia: coretest.Customer(t, pg),
		adm: coretest.Admin(t, pg), adm2: coretest.Admin(t, pg)}
	w.anaWallet, w.anaOther = coretest.Wallet(t, pg, w.ana.ID), coretest.Wallet(t, pg, w.ana.ID)
	w.biaWallet = coretest.Wallet(t, pg, w.bia.ID)
	w.caioUnaware = coretest.Customer(t, pg).ID

	pool := pg.Pool(t, db.Config{Role: "core_worker", MaxConns: 8})
	nc, js, err := bus.Connect(t.Context(), "core-worker")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	loops, err := notifications.Loops(pool, js)
	if err != nil {
		t.Fatal(err)
	}
	publisher := messaging.Publisher{Pool: pool, JS: js}
	runs := []func(context.Context) error{publisher.Run}
	for _, l := range loops {
		runs = append(runs, l.Run)
	}
	for _, run := range runs {
		background(t, run)
	}
	return w
}

func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.pg.Owner.Exec(w.t.Context(), sql, args...); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
}

func (w *world) id(sql string, args ...any) (id uuid.UUID) {
	w.t.Helper()
	if err := w.pg.Owner.QueryRow(w.t.Context(), sql, args...).Scan(&id); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
	return id
}

// settle espera tudo ser publicado e o leitor terminar, para que "ninguém mais recebeu" signifique algo.
func (w *world) settle() {
	w.t.Helper()
	eventually(w.t, "the reader is idle", func() bool {
		var unpublished int
		if err := w.pg.Owner.QueryRow(w.t.Context(), "SELECT count(*) FROM outbox_events WHERE published_at IS NULL").Scan(&unpublished); err != nil {
			w.t.Fatal(err)
		}
		r := w.broker.Reader(w.t, "notifications")
		return unpublished == 0 && r.NumPending == 0 && r.NumAckPending == 0
	})
}

// notices são os avisos, como "quem kind transação", em ordem alfabética.
func (w *world) notices() []string {
	w.t.Helper()
	w.settle()
	names := map[uuid.UUID]string{w.ana.ID: "ana", w.bia.ID: "bia", w.adm.ID: "adm", w.adm2.ID: "adm2", w.caioUnaware: "caio"}
	rows, err := w.pg.Owner.Query(w.t.Context(), "SELECT user_id, kind, transaction_id FROM notifications")
	if err != nil {
		w.t.Fatal(err)
	}
	got := []string{}
	var user uuid.UUID
	var kind string
	var transaction *uuid.UUID
	if _, err := pgx.ForEachRow(rows, []any{&user, &kind, &transaction}, func() error {
		line := names[user] + " " + kind
		if transaction != nil {
			line += " " + transaction.String()
		}
		got = append(got, line)
		return nil
	}); err != nil {
		w.t.Fatal(err)
	}
	slices.Sort(got)
	return got
}

func (w *world) want(lines ...string) {
	w.t.Helper()
	slices.Sort(lines)
	if got := w.notices(); !slices.Equal(got, lines) {
		w.t.Errorf("notices:\n got %q\nwant %q", got, lines)
	}
}

// forget apaga os avisos do preparo.
func (w *world) forget() {
	w.t.Helper()
	w.settle()
	w.exec("DELETE FROM notifications")
}

func move(t *testing.T, tx pgx.Tx, kind string, source, destination, by uuid.UUID, cents int64, key uuid.UUID, reverses *uuid.UUID) (id uuid.UUID) {
	t.Helper()
	err := tx.QueryRow(t.Context(), `INSERT INTO transactions (type, status, source_account_id, destination_account_id,
		amount_cents, initiated_by, idempotency_key, request_hash, trace_id, reverses_transaction_id)
		VALUES ($1, 'completed', $2, $3, $4, $5, $6, sha256(''), repeat('0', 32), $7) RETURNING id`,
		kind, source, destination, cents, by, key, reverses).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), `INSERT INTO ledger_entries (transaction_id, account_id, amount_cents)
		VALUES ($1, $2, -$4::bigint), ($1, $3, $4)`, id, source, destination, cents); err != nil {
		t.Fatal(err)
	}
	return id
}

func (w *world) transfer(source, destination uuid.UUID, by uuid.UUID, cents int64) (id uuid.UUID) {
	w.t.Helper()
	if err := pgx.BeginFunc(w.t.Context(), w.pg.Owner, func(tx pgx.Tx) error {
		id = move(w.t, tx, "transfer", source, destination, by, cents, uuid.New(), nil)
		return nil
	}); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func TestTransactions(t *testing.T) {
	w := start(t)
	coretest.Fund(t, w.pg, w.anaWallet, 1000)
	deposit := w.id("SELECT id FROM transactions WHERE type = 'deposit'")
	// O pedido e o crédito também são eventos de depósito, e só a transação avisa.
	w.want("ana deposit_credited " + deposit.String())
	w.forget()

	paid := w.transfer(w.anaWallet, w.biaWallet, w.ana.ID, 100)
	w.transfer(w.anaWallet, w.anaOther, w.ana.ID, 100) // entre carteiras próprias, ninguém
	w.exec(`INSERT INTO transactions (type, status, rejection_code, source_account_id, destination_account_id, amount_cents,
		initiated_by, idempotency_key, request_hash, trace_id)
		VALUES ('transfer', 'rejected', 'insufficient_funds', $1, $2, 9999, $3, gen_random_uuid(), sha256(''), repeat('0', 32))`,
		w.anaWallet, w.biaWallet, w.ana.ID)
	w.want("bia transfer_received " + paid.String())
}

func TestDeposits(t *testing.T) {
	w := start(t)
	for _, status := range []string{"awaiting_payment", "declined", "expired", "under_review"} {
		id := w.id(`INSERT INTO deposits (user_id, wallet_id, amount_cents, idempotency_key, request_hash, trace_id)
			VALUES ($1, $2, 100, gen_random_uuid(), sha256(''), repeat('0', 32)) RETURNING id`, w.ana.ID, w.anaWallet)
		w.exec("UPDATE deposits SET status = $2 WHERE id = $1", id, status)
	}
	w.exec("UPDATE deposits SET status = 'closed' WHERE status = 'under_review'") // já avisado na análise
	w.want("ana deposit_failed", "ana deposit_failed", "ana deposit_failed")
}

func (w *world) requestReversal(transaction uuid.UUID) uuid.UUID {
	w.t.Helper()
	return w.id(`INSERT INTO reversal_requests (transaction_id, requested_by, reason, idempotency_key, request_hash, trace_id)
		VALUES ($1, $2, 'engano', gen_random_uuid(), sha256(''), repeat('0', 32)) RETURNING id`, transaction, w.ana.ID)
}

func both(kind string, transaction uuid.UUID) []string {
	return []string{"ana " + kind + " " + transaction.String(), "bia " + kind + " " + transaction.String()}
}

func TestReversals(t *testing.T) {
	w := start(t)
	coretest.Fund(t, w.pg, w.anaWallet, 1000)

	// Vencido: pedido há mais de 7 dias, o que só o relógio no passado permite.
	var old, stale uuid.UUID
	coretest.At(t, w.pg, time.Now().Add(-8*24*time.Hour), func() {
		old = w.transfer(w.anaWallet, w.biaWallet, w.ana.ID, 100)
		stale = w.requestReversal(old)
	})
	w.forget()
	w.exec("UPDATE reversal_requests SET status = 'expired', decided_at = now() WHERE id = $1", stale)
	w.want(both("reversal_expired", old)...)

	denied := w.transfer(w.anaWallet, w.biaWallet, w.ana.ID, 100)
	approved := w.transfer(w.anaWallet, w.biaWallet, w.ana.ID, 100)
	w.forget()
	first := w.requestReversal(denied)
	w.want(both("reversal_requested", denied)...)
	w.forget()
	w.exec("UPDATE reversal_requests SET status = 'denied', denied_by = $2, denial_reason = 'não', decided_at = now() WHERE id = $1", first, w.adm.ID)
	w.want(both("reversal_denied", denied)...)

	second := w.requestReversal(approved)
	w.forget()
	// A aprovação e o movimento do estorno não avisam: só a decisão.
	if err := pgx.BeginFunc(t.Context(), w.pg.Owner, func(tx pgx.Tx) error {
		if _, err := tx.Exec(t.Context(), "INSERT INTO reversal_approvals (request_id, admin_id) VALUES ($1, $2)", second, w.adm.ID); err != nil {
			return err
		}
		move(t, tx, "reversal", w.biaWallet, w.anaWallet, w.ana.ID, 100, second, &approved)
		_, err := tx.Exec(t.Context(), "UPDATE reversal_requests SET status = 'approved', decided_at = now() WHERE id = $1", second)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	w.want(both("reversal_approved", approved)...)
}

// act grava um ato; os que aliviam uma proteção ficam pendentes até outro administrador aplicar.
func (w *world) act(kind, column string, target uuid.UUID, limit any) uuid.UUID {
	w.t.Helper()
	return w.id(`INSERT INTO admin_actions (kind, `+column+`, new_limit_cents, reason, requested_by, trace_id)
		VALUES ($1, $2, $3, 'motivo', $4, repeat('0', 32)) RETURNING id`, kind, target, limit, w.adm.ID)
}

func (w *world) confirm(action uuid.UUID) {
	w.t.Helper()
	w.exec("UPDATE admin_actions SET status = 'applied', decided_by = $2, decided_at = now() WHERE id = $1", action, w.adm2.ID)
}

func TestAdminActions(t *testing.T) {
	w := start(t)
	w.act("freeze_wallet", "target_wallet_id", w.biaWallet, nil)
	w.want("bia wallet_frozen")
	w.forget()

	thaw := w.act("unfreeze_wallet", "target_wallet_id", w.biaWallet, nil)
	w.want() // pedido ainda pendente
	w.confirm(thaw)
	w.want("bia wallet_unfrozen")
	w.forget()

	w.act("lower_limit", "target_user_id", w.ana.ID, 100)
	w.want("ana limit_changed")
	w.forget()
	w.confirm(w.act("raise_limit", "target_user_id", w.ana.ID, 200))
	w.want("ana limit_changed")
	w.forget()

	denied := w.act("raise_limit", "target_user_id", w.ana.ID, 300)
	w.exec("UPDATE admin_actions SET status = 'denied', decided_by = $2, decided_at = now() WHERE id = $1", denied, w.adm2.ID)
	w.act("revoke_sessions", "target_user_id", w.ana.ID, nil) // não é troca de credencial
	w.want()

	// Um aumento cancelado pela proteção nova e um vencido não mudaram o limite: só a redução avisa.
	cancelled := w.act("raise_limit", "target_user_id", w.ana.ID, 300)
	w.act("lower_limit", "target_user_id", w.ana.ID, 50)
	w.want("ana limit_changed")
	w.forget()
	var expired uuid.UUID
	coretest.At(t, w.pg, time.Now().Add(-25*time.Hour), func() { expired = w.act("raise_limit", "target_user_id", w.ana.ID, 300) })
	w.exec("UPDATE admin_actions SET status = 'expired', decided_at = now() WHERE id = $1", expired)
	w.want()
	for id, status := range map[uuid.UUID]string{cancelled: "cancelled", expired: "expired"} {
		w.event("data->>'id' = $1 AND data->>'status' = $2", id.String(), status) // o evento existiu, e ninguém foi avisado
	}

	w.exec("INSERT INTO second_factors (user_id, secret_ciphertext, confirmed_at) VALUES ($1, 'x', now())", w.ana.ID)
	w.confirm(w.act("reset_second_factor", "target_user_id", w.ana.ID, nil))
	w.want("ana security_changed")
}

func (w *world) security(action string, actor, subject any, details string) {
	w.t.Helper()
	w.exec("SELECT record_security_event($1, $2, $3, $4::jsonb, NULL)", action, actor, subject, details)
}

func TestSecurity(t *testing.T) {
	w := start(t)
	for _, action := range []string{"password_changed", "second_factor_enabled", "second_factor_replaced", "second_factor_disabled"} {
		w.security(action, w.ana.ID, w.ana.ID, "{}")
		w.want("ana security_changed")
		w.forget()
	}
	w.security("limit_lowered", w.bia.ID, w.bia.ID, `{"new_limit_cents": 1}`)
	w.want("bia limit_changed")
	w.forget()

	for _, action := range []string{"login_succeeded", "login_failed", "second_factor_failed", "recovery_code_used",
		"logout", "signed_up", "wallet_created", "customer_viewed"} {
		w.security(action, w.adm.ID, w.ana.ID, "{}")
	}
	w.security("login_failed", nil, nil, "{}")
	w.want()

	// O administrador não tem onde ler avisos: o que ele troca na própria conta não vira um.
	admin := w.pg.Pool(t, db.Config{Role: "core_admin"})
	for _, action := range []string{"password_changed", "second_factor_enabled", "second_factor_replaced"} {
		if _, err := admin.Exec(t.Context(), "SELECT record_security_event($1, $2, $2, '{}', NULL)", action, w.adm.ID); err != nil {
			t.Fatal(err)
		}
	}
	w.want()
}

func TestResolvedAlert(t *testing.T) {
	w := start(t)
	alert := uuid.New()
	w.exec("INSERT INTO risk_alerts (id, rule, subject_user_id, detected_at) VALUES ($1, 'many_transfers', $2, now())", alert, w.ana.ID)
	w.exec("UPDATE risk_alerts SET status = 'dismissed', resolved_by = $2, resolution = 'ok', resolved_at = now() WHERE id = $1", alert, w.adm.ID)
	w.want()
}

// event lê do outbox o envelope que o publicador mandaria.
func (w *world) event(where string, args ...any) (e messages.Event) {
	w.t.Helper()
	var data []byte
	if err := w.pg.Owner.QueryRow(w.t.Context(), "SELECT id, seq, type, occurred_at, data FROM outbox_events WHERE "+where, args...).
		Scan(&e.ID, &e.Seq, &e.Type, &e.OccurredAt, &data); err != nil {
		w.t.Fatal(err)
	}
	e.Data = data
	return e
}

func TestRepeatedAndOutOfOrder(t *testing.T) {
	w := start(t)
	coretest.Fund(t, w.pg, w.anaWallet, 1000)
	paid := w.transfer(w.anaWallet, w.biaWallet, w.ana.ID, 100)
	request := w.requestReversal(paid)
	w.exec("UPDATE reversal_requests SET status = 'denied', denied_by = $2, denial_reason = 'não', decided_at = now() WHERE id = $1", request, w.adm.ID)
	w.forget()

	decided := w.event("type = 'core.reversal_request.changed.v1' AND data->>'status' = 'denied'")
	asked := w.event("type = 'core.reversal_request.changed.v1' AND data->>'status' = 'pending'")
	transferred := w.event("data->>'id' = $1", paid.String())
	for _, e := range []messages.Event{decided, asked, transferred, asked, transferred, decided} {
		w.broker.Publish(t, e) // cada publicação leva outro Nats-Msg-Id
	}
	w.want(append(append(both("reversal_requested", paid), both("reversal_denied", paid)...), "bia transfer_received "+paid.String())...)
}

func TestDeadMessage(t *testing.T) {
	w := start(t)
	// Uma conta que não existe: o aviso não pode ser gravado, em nenhuma das entregas.
	bad := messages.Event{ID: uuid.New(), Type: "core.security.recorded.v1", OccurredAt: time.Now(),
		Data: json.RawMessage(`{"action":"password_changed","subject_user_id":"` + uuid.NewString() + `"}`)}
	w.broker.Publish(t, bad)
	w.broker.Publish(t, messages.Event{Type: "core.security.recorded.v1", Raw: []byte("lixo\x00")})
	w.security("password_changed", w.ana.ID, w.ana.ID, "{}")
	w.want("ana security_changed") // as outras passam

	var consumer, payload, lastError string
	if err := w.pg.Owner.QueryRow(t.Context(), "SELECT consumer, payload, last_error FROM dead_messages WHERE event_id = $1", bad.ID).
		Scan(&consumer, &payload, &lastError); err != nil {
		t.Fatal(err)
	}
	if consumer != "notifications" || !strings.Contains(payload, bad.ID.String()) || !strings.Contains(lastError, "foreign key") {
		t.Errorf("got consumer %q, payload %q, error %q", consumer, payload, lastError)
	}
	var dead int
	if err := w.pg.Owner.QueryRow(t.Context(), "SELECT count(*) FROM dead_messages").Scan(&dead); err != nil || dead != 2 {
		t.Errorf("got %d dead messages, %v; want the bad one and the illegible one", dead, err)
	}

	// Reprocessada, morre de novo: volta a contar entre as mortas, com a causa nova.
	w.exec("UPDATE dead_messages SET replayed_at = now(), last_error = 'a causa antiga' WHERE event_id = $1", bad.ID)
	w.broker.Publish(t, bad)
	w.settle()
	if err := w.pg.Owner.QueryRow(t.Context(), "SELECT count(*) FROM dead_messages WHERE event_id = $1 AND replayed_at IS NULL AND last_error LIKE '%foreign key%'",
		bad.ID).Scan(&dead); err != nil || dead != 1 {
		t.Errorf("got %d open rows with the new cause, %v; want 1", dead, err)
	}
}

// client fala com as rotas de verdade como uma pessoa.
func client(t *testing.T, pg *testkit.PG) func(person uuid.UUID, method, path string) (int, []byte) {
	t.Helper()
	coretest.Keys(t)
	pool := pg.Pool(t, db.Config{Role: "core_api"})
	api, err := appserver.New(pool)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(web.Handler("app", api, nil, pool))
	t.Cleanup(server.Close)
	return func(person uuid.UUID, method, path string) (int, []byte) {
		t.Helper()
		var token string
		if err := db.InTx(t.Context(), pool, func(tx pgx.Tx) (err error) {
			token, err = session.Create(t.Context(), tx, person, 0, "app", "full", false)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		r, err := http.NewRequestWithContext(t.Context(), method, server.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.AddCookie(session.Cookie("app", token))
		res, err := server.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		var body json.RawMessage
		if res.StatusCode != http.StatusNoContent {
			if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
		}
		return res.StatusCode, body
	}
}

type page struct {
	Items  []appapi.Notification `json:"items"`
	Next   *string               `json:"next_cursor"`
	Unread int                   `json:"unread_count"`
}

func TestListAndRead(t *testing.T) {
	pg := testkit.Postgres(t, "core")
	ana, bia := coretest.Customer(t, pg), coretest.Customer(t, pg)
	anaWallet, biaWallet := coretest.Wallet(t, pg, ana.ID), coretest.Wallet(t, pg, bia.ID)
	coretest.Fund(t, pg, anaWallet, 1000)
	w := &world{t: t, pg: pg}
	paid := w.transfer(anaWallet, biaWallet, ana.ID, 600)
	do := client(t, pg)

	list := func(person uuid.UUID, query string) (p page) {
		t.Helper()
		status, body := do(person, http.MethodGet, "/v1/notifications"+query)
		if status != http.StatusOK {
			t.Fatalf("GET %s: %d %s", query, status, body)
		}
		if err := json.Unmarshal(body, &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if status, body := do(ana.ID, http.MethodGet, "/v1/notifications"); status != http.StatusOK ||
		strings.TrimSpace(string(body)) != `{"items":[],"next_cursor":null,"unread_count":0}` {
		t.Errorf("empty list: %d %s", status, body)
	}

	add := func(person uuid.UUID, kind string, transaction *uuid.UUID) uuid.UUID {
		return w.id("INSERT INTO notifications (user_id, event_id, kind, transaction_id) VALUES ($1, gen_random_uuid(), $2, $3) RETURNING id",
			person, kind, transaction)
	}
	frozen := add(bia.ID, "wallet_frozen", nil)
	received := add(bia.ID, "transfer_received", &paid)
	asked := add(ana.ID, "reversal_requested", &paid)

	first := list(bia.ID, "?limit=1")
	if first.Unread != 2 || len(first.Items) != 1 || first.Next == nil || first.Items[0].Id != received {
		t.Fatalf("first page: %+v", first)
	}
	n := first.Items[0]
	if n.Kind != appapi.NotificationKindTransferReceived || *n.TransactionId != paid || *n.AmountCents != 600 ||
		*n.CounterpartyLabel != ana.Name || n.ReadAt != nil || n.CreatedAt.IsZero() {
		t.Errorf("received: %+v", n)
	}
	second := list(bia.ID, "?limit=1&cursor="+*first.Next)
	if len(second.Items) != 1 || second.Next != nil || second.Items[0].Id != frozen || second.Items[0].TransactionId != nil ||
		second.Items[0].AmountCents != nil || second.Items[0].CounterpartyLabel != nil {
		t.Errorf("second page: %+v", second)
	}
	if got := list(ana.ID, "").Items; len(got) != 1 || *got[0].CounterpartyLabel != bia.Name {
		t.Errorf("the payer sees the other side: %+v", got)
	}
	for _, query := range []string{"?limit=0", "?cursor=nada"} {
		if status, _ := do(bia.ID, http.MethodGet, "/v1/notifications"+query); status != http.StatusUnprocessableEntity {
			t.Errorf("GET %s: %d, want 422", query, status)
		}
	}

	read := func(person, id uuid.UUID) int {
		t.Helper()
		status, _ := do(person, http.MethodPost, "/v1/notifications/"+id.String()+"/read")
		return status
	}
	for _, other := range []uuid.UUID{asked, uuid.New()} { // alheio e inexistente, iguais
		if status := read(bia.ID, other); status != http.StatusNotFound {
			t.Errorf("got %d, want 404", status)
		}
	}
	if list(ana.ID, "").Items[0].ReadAt != nil {
		t.Error("someone else marked it as read")
	}
	if status := read(bia.ID, received); status != http.StatusNoContent {
		t.Fatalf("read: %d", status)
	}
	at := list(bia.ID, "").Items[0].ReadAt
	if status := read(bia.ID, received); status != http.StatusNoContent || at == nil {
		t.Fatalf("read again: %d, %v", status, at)
	}
	after := list(bia.ID, "")
	if after.Unread != 1 || !after.Items[0].ReadAt.Equal(*at) {
		t.Errorf("after reading twice: %+v", after)
	}
}

// background executa run até o fim do teste.
func background(t *testing.T, run func(context.Context) error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context())) // o de t termina antes do Cleanup
	done := make(chan error, 1)
	go func() { done <- run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("returned %v", err)
		}
	})
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s: timed out", what)
		}
	}
}
