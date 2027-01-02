package administration_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"flowbank/core/internal/adminapi"
	"flowbank/core/internal/coretest"
	"flowbank/core/internal/session"
	"flowbank/pkg/platform/db"
)

// actionAnswer é a resposta de uma rota de /actions: um ato, uma lista ou um problema.
type actionAnswer struct {
	status     int
	raw        string
	Code       string                 `json:"code"`
	Title      string                 `json:"title"`
	Fields     map[string]string      `json:"fields"`
	Status     any                    `json:"status"` // texto em um ato, número em um problema
	Items      []adminapi.AdminAction `json:"items"`
	NextCursor *string                `json:"next_cursor"`
	adminapi.AdminAction
}

// send não usa t.Fatal, porque também roda fora da goroutine do teste.
func (w *world) send(t *testing.T, token, method, path, body string) (a actionAnswer) {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), method, "/v1"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(&http.Cookie{Name: session.CookieName("admin"), Value: token}) //nolint:gosec // é o pedido do navegador
	rec := httptest.NewRecorder()
	w.handler.ServeHTTP(rec, r)
	if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
		t.Errorf("%s %s: %v in %q", method, path, err, rec.Body.String())
	}
	a.status, a.raw = rec.Code, rec.Body.String()
	return a
}

func (w *world) act(t *testing.T, token, kind string, wallet uuid.UUID) actionAnswer {
	t.Helper()
	return w.send(t, token, http.MethodPost, "/actions", fmt.Sprintf(`{"kind":%q,"wallet_id":%q,"reason":"suspeita de golpe"}`, kind, wallet))
}

// decide chama confirm ou deny.
func (w *world) decide(t *testing.T, token, verb string, id uuid.UUID) actionAnswer {
	t.Helper()
	return w.send(t, token, http.MethodPost, "/actions/"+id.String()+"/"+verb, "")
}

func (a actionAnswer) want(t *testing.T, status int, code string) actionAnswer {
	t.Helper()
	if a.status != status || a.Code != code {
		t.Fatalf("got %d %s, want %d %s", a.status, a.raw, status, code)
	}
	return a
}

func (w *world) wallet(t *testing.T) uuid.UUID {
	t.Helper()
	return coretest.Wallet(t, w.PG, coretest.Customer(t, w.PG).ID)
}

// frozenAt é nil em uma carteira livre.
func (w *world) frozenAt(t *testing.T, wallet uuid.UUID) (at *time.Time) {
	t.Helper()
	if err := w.Owner.QueryRow(t.Context(), "SELECT frozen_at FROM accounts WHERE id = $1", wallet).Scan(&at); err != nil {
		t.Fatal(err)
	}
	return at
}

func (w *world) statusOf(t *testing.T, action uuid.UUID) (status string) {
	t.Helper()
	if err := w.Owner.QueryRow(t.Context(), "SELECT status FROM admin_actions WHERE id = $1", action).Scan(&status); err != nil {
		t.Fatal(err)
	}
	return status
}

// pending é uma carteira bloqueada por token, com o desbloqueio pedido por ele.
func (w *world) pending(t *testing.T, token string) (wallet, request uuid.UUID) {
	t.Helper()
	wallet = w.wallet(t)
	w.act(t, token, "freeze_wallet", wallet).want(t, http.StatusCreated, "")
	return wallet, w.act(t, token, "unfreeze_wallet", wallet).want(t, http.StatusCreated, "").Id
}

// B1.
func TestFreeze(t *testing.T) {
	w := start(t)
	wallet := w.wallet(t)
	admin, rita := w.signIn(t)

	// Os campos de outros atos são ignorados, e o motivo sai aparado.
	a := w.send(t, rita, http.MethodPost, "/actions", fmt.Sprintf(
		`{"kind":"freeze_wallet","wallet_id":%q,"reason":"  golpe  ","user_id":%q,"deposit_id":%q,"new_limit_cents":1}`,
		wallet, uuid.New(), uuid.New())).want(t, http.StatusCreated, "")
	if a.Status != "applied" || a.DecidedBy != nil || a.DecidedAt == nil || a.Kind != adminapi.FreezeWallet || a.Reason != "golpe" ||
		a.RequestedBy != admin.ID || a.WalletId == nil || *a.WalletId != wallet || a.UserId != nil || a.DepositId != nil || a.NewLimitCents != nil {
		t.Errorf("got %s", a.raw)
	}
	first := w.frozenAt(t, wallet)
	if first == nil {
		t.Fatal("the wallet is not frozen")
	}
	if n := w.count(t, "SELECT count(*) FROM admin_actions WHERE id = $1 AND requested_by = $2 AND reason = 'golpe' AND trace_id <> repeat('0', 32)",
		a.Id, admin.ID); n != 1 {
		t.Error("the author and the reason were not recorded")
	}
	// Bloquear de novo é aceito e a data continua a do primeiro.
	w.act(t, rita, "freeze_wallet", wallet).want(t, http.StatusCreated, "")
	if again := w.frozenAt(t, wallet); again == nil || !again.Equal(*first) {
		t.Errorf("frozen at %v, then at %v", first, again)
	}
}

// B2.
func TestUnfreeze(t *testing.T) {
	w := start(t)
	_, rita := w.signIn(t)
	other, caio := w.signIn(t)
	wallet, request := w.pending(t, rita)

	if w.statusOf(t, request) != "pending" || w.frozenAt(t, wallet) == nil {
		t.Fatal("the request is not pending, or it already freed the wallet")
	}
	a := w.decide(t, caio, "confirm", request).want(t, http.StatusOK, "")
	if a.Id != request || a.Status != "applied" || a.DecidedBy == nil || *a.DecidedBy != other.ID || a.DecidedAt == nil {
		t.Errorf("got %s", a.raw)
	}
	if w.frozenAt(t, wallet) != nil {
		t.Error("the wallet is still frozen")
	}
}

// B3.
func TestOwnRequest(t *testing.T) {
	w := start(t)
	_, rita := w.signIn(t)
	wallet, request := w.pending(t, rita)

	a := w.decide(t, rita, "confirm", request).want(t, http.StatusForbidden, "second_person_required")
	if a.Title != "Outro administrador precisa confirmar este pedido." {
		t.Errorf("got %s", a.raw)
	}
	if w.statusOf(t, request) != "pending" || w.frozenAt(t, wallet) == nil {
		t.Error("the refusal changed something")
	}
}

// B4.
func TestSecondRequest(t *testing.T) {
	w := start(t)
	_, rita := w.signIn(t)
	_, caio := w.signIn(t)
	wallet, _ := w.pending(t, rita)

	a := w.act(t, caio, "unfreeze_wallet", wallet).want(t, http.StatusConflict, "action_exists")
	if a.Title != "Já existe um pedido em aberto deste tipo para o mesmo alvo." {
		t.Errorf("got %s", a.raw)
	}
}

// B5.
func TestFreezeCancelsRequest(t *testing.T) {
	w := start(t)
	_, rita := w.signIn(t)
	_, caio := w.signIn(t)
	wallet, request := w.pending(t, rita)

	w.act(t, rita, "freeze_wallet", wallet).want(t, http.StatusCreated, "")
	if got := w.statusOf(t, request); got != "cancelled" {
		t.Errorf("the request is %s, want cancelled", got)
	}
	a := w.decide(t, caio, "confirm", request).want(t, http.StatusConflict, "already_decided")
	if a.Title != "Este pedido já foi decidido, cancelado ou venceu." {
		t.Errorf("got %s", a.raw)
	}
	w.decide(t, caio, "deny", request).want(t, http.StatusConflict, "already_decided")
	if w.frozenAt(t, wallet) == nil {
		t.Error("the wallet is free")
	}
}

// B6. O bloqueio chega enquanto um pedido de desbloqueio ainda não foi gravado: ele espera e anula o pedido.
func TestFreezeWaitsForRequest(t *testing.T) {
	w := start(t)
	_, rita := w.signIn(t)
	other, caio := w.signIn(t)
	wallet := w.wallet(t)
	w.act(t, rita, "freeze_wallet", wallet).want(t, http.StatusCreated, "")

	// O banco encerra esta transação se ela ficar parada por 2 segundos.
	tx, err := w.Pool(t, db.Config{Role: "core_admin"}).Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	var request uuid.UUID
	if err := tx.QueryRow(t.Context(), `INSERT INTO admin_actions (kind, target_wallet_id, reason, requested_by, trace_id)
		VALUES ('unfreeze_wallet', $1, 'engano', $2, repeat('a', 32)) RETURNING id`, wallet, other.ID).Scan(&request); err != nil {
		t.Fatal(err)
	}
	freeze := make(chan actionAnswer, 1)
	go func() { freeze <- w.act(t, rita, "freeze_wallet", wallet) }()
	for deadline := time.Now().Add(1500 * time.Millisecond); w.count(t,
		"SELECT count(*) FROM pg_stat_activity WHERE $1::int = ANY(pg_blocking_pids(pid))", tx.Conn().PgConn().PID()) == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the freeze did not come to wait")
		}
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	(<-freeze).want(t, http.StatusCreated, "")
	if got := w.statusOf(t, request); got != "cancelled" {
		t.Errorf("the request is %s, want cancelled", got)
	}
	w.decide(t, caio, "confirm", request).want(t, http.StatusConflict, "already_decided")
}

// B7.
func TestLateDecision(t *testing.T) {
	w := start(t)
	_, rita := w.signIn(t)
	_, caio := w.signIn(t)
	var wallet, request uuid.UUID
	coretest.At(t, w.PG, time.Now().Add(-24*time.Hour-time.Minute), func() { wallet, request = w.pending(t, rita) })

	w.decide(t, caio, "confirm", request).want(t, http.StatusConflict, "already_decided")
	w.decide(t, caio, "deny", request).want(t, http.StatusConflict, "already_decided")
	w.decide(t, rita, "deny", request).want(t, http.StatusConflict, "already_decided")
	// Recusar é desfeito: o banco aceitaria, e quem marca o vencimento é o core-worker.
	if got := w.statusOf(t, request); got != "pending" || w.frozenAt(t, wallet) == nil {
		t.Errorf("the request is %s, want pending and the wallet frozen", got)
	}
}

// B8.
func TestRemovedRequester(t *testing.T) {
	w := start(t)
	admin, rita := w.signIn(t)
	_, caio := w.signIn(t)
	wallet, request := w.pending(t, rita)
	w.exec(t, "SELECT remove_admin($1)", admin.ID)

	w.decide(t, caio, "confirm", request).want(t, http.StatusConflict, "already_decided")
	if w.frozenAt(t, wallet) == nil {
		t.Error("the wallet is free")
	}
}

// B9.
func TestTwoConfirmations(t *testing.T) {
	w := start(t)
	_, rita := w.signIn(t)
	_, caio := w.signIn(t)
	_, lia := w.signIn(t)
	wallet, request := w.pending(t, rita)

	var wg sync.WaitGroup
	answers := make([]actionAnswer, 2)
	for i, token := range []string{caio, lia} {
		wg.Go(func() { answers[i] = w.decide(t, token, "confirm", request) })
	}
	wg.Wait()
	got := []string{fmt.Sprint(answers[0].status, answers[0].Code), fmt.Sprint(answers[1].status, answers[1].Code)}
	slices.Sort(got)
	if want := []string{"200", "409already_decided"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if w.frozenAt(t, wallet) != nil {
		t.Error("the wallet is still frozen")
	}
}

// B10.
func TestNoRecentCode(t *testing.T) {
	w := start(t)
	_, rita := w.signIn(t)
	admin, caio := w.signIn(t)
	wallet, request := w.pending(t, rita)
	free := w.wallet(t)
	w.exec(t, "UPDATE sessions SET strong_auth_at = clock_timestamp() - interval '5 minutes 1 second' WHERE user_id = $1", admin.ID)

	for name, a := range map[string]actionAnswer{
		"freeze":                   w.act(t, caio, "freeze_wallet", free),
		"unfreeze":                 w.act(t, caio, "unfreeze_wallet", wallet),
		"unfreeze a free wallet":   w.act(t, caio, "unfreeze_wallet", free),
		"freeze a missing wallet":  w.act(t, caio, "freeze_wallet", uuid.New()),
		"unfreeze missing wallet":  w.act(t, caio, "unfreeze_wallet", uuid.New()),
		"confirm":                  w.decide(t, caio, "confirm", request),
		"deny":                     w.decide(t, caio, "deny", request),
		"confirm a missing action": w.decide(t, caio, "confirm", uuid.New()),
	} {
		if a.status != http.StatusForbidden || a.Code != "step_up_required" {
			t.Errorf("%s: got %d %s, want 403 step_up_required", name, a.status, a.raw)
		}
	}
	if n := w.count(t, "SELECT count(*) FROM admin_actions"); n != 2 || w.statusOf(t, request) != "pending" || w.frozenAt(t, free) != nil {
		t.Errorf("%d actions: something was written", n)
	}
	// A lista não pede código.
	if a := w.send(t, caio, http.MethodGet, "/actions", "").want(t, http.StatusOK, ""); len(a.Items) != 2 {
		t.Errorf("list: got %s", a.raw)
	}
}

// B11.
func TestDeny(t *testing.T) {
	w := start(t)
	admin, rita := w.signIn(t)
	other, caio := w.signIn(t)
	wallet, request := w.pending(t, rita)

	a := w.decide(t, caio, "deny", request).want(t, http.StatusOK, "")
	if a.Status != "denied" || a.DecidedBy == nil || *a.DecidedBy != other.ID || a.DecidedAt == nil {
		t.Errorf("denied by another: got %s", a.raw)
	}
	request = w.act(t, rita, "unfreeze_wallet", wallet).want(t, http.StatusCreated, "").Id
	a = w.decide(t, rita, "deny", request).want(t, http.StatusOK, "")
	if a.Status != "denied" || a.DecidedBy == nil || *a.DecidedBy != admin.ID {
		t.Errorf("withdrawn: got %s", a.raw)
	}
	if w.frozenAt(t, wallet) == nil {
		t.Error("the wallet is free")
	}
}

// B12.
func TestRefusedActions(t *testing.T) {
	w := start(t)
	_, rita := w.signIn(t)
	wallet := w.wallet(t)

	for _, id := range []uuid.UUID{uuid.New(), uuid.MustParse(provider), uuid.Nil} {
		for _, kind := range []string{"freeze_wallet", "unfreeze_wallet"} {
			if a := w.act(t, rita, kind, id); a.status != http.StatusNotFound || a.Code != "not_found" {
				t.Errorf("%s of %s: got %d %s, want 404", kind, id, a.status, a.raw)
			}
		}
	}
	for _, verb := range []string{"confirm", "deny"} {
		w.decide(t, rita, verb, uuid.New()).want(t, http.StatusNotFound, "not_found")
	}
	free := w.act(t, rita, "unfreeze_wallet", wallet).want(t, http.StatusUnprocessableEntity, "validation_failed")
	if free.Fields["wallet_id"] != "Esta carteira não está bloqueada." {
		t.Errorf("unfreeze a free wallet: got %s", free.raw)
	}

	for body, fields := range map[string][]string{
		`{"reason":"x"}`:                                                   {"kind"},
		`{"kind":"delete_wallet","reason":"x"}`:                            {"kind"},
		`{"kind":"freeze_wallet","reason":"x"}`:                            {"wallet_id"},
		`{"kind":"unfreeze_wallet"}`:                                       {"reason", "wallet_id"},
		`{"kind":"freeze_wallet","wallet_id":"W","reason":"   "}`:          {"reason"},
		`{"kind":"freeze_wallet","wallet_id":"W","reason":"a\nb"}`:         {"reason"},
		`{"kind":"freeze_wallet","wallet_id":"W","reason":"` + long + `"}`: {"reason"},
	} {
		a := w.send(t, rita, http.MethodPost, "/actions", strings.Replace(body, "W", wallet.String(), 1))
		got := make([]string, 0, len(a.Fields))
		for name := range a.Fields {
			got = append(got, name)
		}
		slices.Sort(got)
		if a.status != http.StatusUnprocessableEntity || a.Code != "validation_failed" || !slices.Equal(got, fields) {
			t.Errorf("%.80s: got %d %s, want 422 on %v", body, a.status, a.raw, fields)
		}
	}
	for _, kind := range []string{"lower_limit", "revoke_sessions", "close_deposit", "raise_limit", "reset_second_factor"} {
		if a := w.act(t, rita, kind, wallet); a.status != http.StatusNotImplemented {
			t.Errorf("%s: got %d %s, want 501", kind, a.status, a.raw)
		}
	}
	if n := w.count(t, "SELECT count(*) FROM admin_actions"); n != 0 {
		t.Errorf("%d actions, want none", n)
	}
	// O limite conta caracteres, não bytes.
	w.send(t, rita, http.MethodPost, "/actions", fmt.Sprintf(`{"kind":"freeze_wallet","wallet_id":%q,"reason":%q}`,
		wallet, strings.Repeat("é", 500))).want(t, http.StatusCreated, "")
}

var long = strings.Repeat("a", 501)

// B13.
func TestListActions(t *testing.T) {
	w := start(t)
	admin, rita := w.signIn(t)
	list := func(query string) actionAnswer {
		t.Helper()
		return w.send(t, rita, http.MethodGet, "/actions"+query, "")
	}
	ids := func(a actionAnswer) (ids []uuid.UUID) {
		t.Helper()
		a.want(t, http.StatusOK, "")
		for _, item := range a.Items {
			ids = append(ids, item.Id)
		}
		return ids
	}
	if a := list("").want(t, http.StatusOK, ""); !strings.Contains(a.raw, `"items":[]`) || !strings.Contains(a.raw, `"next_cursor":null`) {
		t.Errorf("empty: got %s", a.raw)
	}

	// Um ato de outro tipo, que esta entrega não cria, também aparece.
	customer := coretest.Customer(t, w.PG)
	var limit uuid.UUID
	if err := w.Owner.QueryRow(t.Context(), `INSERT INTO admin_actions (kind, target_user_id, new_limit_cents, reason, requested_by, trace_id)
		VALUES ('lower_limit', $1, 100, 'pedido', $2, repeat('a', 32)) RETURNING id`, customer.ID, admin.ID).Scan(&limit); err != nil {
		t.Fatal(err)
	}
	wallet := w.wallet(t)
	freeze := w.act(t, rita, "freeze_wallet", wallet).want(t, http.StatusCreated, "").Id
	request := w.act(t, rita, "unfreeze_wallet", wallet).want(t, http.StatusCreated, "").Id

	all := list("")
	if got := ids(all); !slices.Equal(got, []uuid.UUID{request, freeze, limit}) || all.NextCursor != nil {
		t.Errorf("newest first: got %s", all.raw)
	}
	if last := all.Items[len(all.Items)-1]; last.UserId == nil || *last.UserId != customer.ID || last.WalletId != nil ||
		last.NewLimitCents == nil || *last.NewLimitCents != 100 {
		t.Errorf("another kind: got %s", all.raw)
	}
	for status, want := range map[string][]uuid.UUID{"pending": {request}, "applied": {freeze, limit}, "denied": nil, "cancelled": nil, "expired": nil} {
		a := list("?status=" + status)
		if got := ids(a); !slices.Equal(got, want) || want == nil && !strings.Contains(a.raw, `"items":[]`) {
			t.Errorf("%s: got %s", status, a.raw)
		}
	}

	page := list("?limit=2")
	if got := ids(page); !slices.Equal(got, []uuid.UUID{request, freeze}) || page.NextCursor == nil {
		t.Fatalf("first page: got %s", page.raw)
	}
	page = list("?limit=2&cursor=" + *page.NextCursor)
	if got := ids(page); !slices.Equal(got, []uuid.UUID{limit}) || page.NextCursor != nil {
		t.Errorf("second page: got %s", page.raw)
	}
	for query, field := range map[string]string{"?cursor=abc": "cursor", "?limit=101": "limit", "?status=done": "status"} {
		if a := list(query); a.status != http.StatusUnprocessableEntity || a.Fields[field] == "" {
			t.Errorf("%s: got %d %s, want 422 on %s", query, a.status, a.raw, field)
		}
	}
	// Não é auditada.
	if n := w.count(t, "SELECT count(*) FROM outbox_events WHERE type LIKE '%security%'"); n != 0 {
		t.Errorf("%d security events, want none", n)
	}
}
