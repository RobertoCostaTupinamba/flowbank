package deposits_test

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"flowbank/core/internal/coretest"
	"flowbank/core/internal/ledger"
	"flowbank/pkg/platform/db"
)

func (a answer) wants(t *testing.T, name string, status int, code string, fields ...string) {
	t.Helper()
	var got []string
	for field := range a.Problem.Fields {
		got = append(got, field)
	}
	slices.Sort(got)
	if a.status != status || a.Problem.Code != code || !slices.Equal(got, fields) {
		t.Errorf("%s: got %d %s, want %d %s in %v", name, a.status, a.raw, status, code, fields)
	}
}

// together chama fn n vezes ao mesmo tempo.
func together(n int, fn func(i int)) {
	var all sync.WaitGroup
	begin := make(chan struct{})
	for i := range n {
		all.Go(func() { <-begin; fn(i) })
	}
	close(begin)
	all.Wait()
}

func TestDepositRequests(t *testing.T) {
	w := start(t)
	ana, bia := w.person(t), w.person(t)
	admin := coretest.Admin(t, w.pg)

	t.Run("accepted and repeated", func(t *testing.T) {
		key := uuid.New()
		first := w.ask(t, ana, key, ana.wallet, 1500)
		if first.status != http.StatusAccepted || first.header.Get("Idempotent-Replayed") != "" || first.AmountCents != 1500 || first.WalletId != ana.wallet ||
			first.Status != "requested" || first.PaymentUrl != nil || first.TransactionId != nil || time.Since(first.CreatedAt).Abs() > time.Minute {
			t.Errorf("got %d %v %s", first.status, first.header, first.raw)
		}
		again := w.ask(t, ana, key, ana.wallet, 1500)
		if again.status != http.StatusAccepted || again.header.Get("Idempotent-Replayed") != "true" || again.raw != first.raw {
			t.Errorf("again: got %d %v %s, want %s", again.status, again.header, again.raw, first.raw)
		}
		hash := sha256.Sum256([]byte("deposit\n" + ana.wallet.String() + "\n1500"))
		if got := w.text(t, "SELECT encode(request_hash, 'hex') FROM deposits WHERE id = $1", first.Id); got != hex.EncodeToString(hash[:]) {
			t.Errorf("request_hash %s", got)
		}
		other := coretest.Wallet(t, w.pg, ana.id)
		w.ask(t, ana, key, ana.wallet, 1501).wants(t, "other amount", 422, "idempotency_key_reused")
		w.ask(t, ana, key, other, 1500).wants(t, "other wallet", 422, "idempotency_key_reused")
		if b := w.ask(t, bia, key, bia.wallet, 1500); b.status != http.StatusAccepted || b.Id == first.Id {
			t.Errorf("the key of another person: got %d %s", b.status, b.raw)
		}
	})

	t.Run("twenty times at once", func(t *testing.T) {
		key, answers := uuid.New(), make([]answer, 20)
		// Com a carteira presa, vários pedidos se cruzam antes de o primeiro gravar.
		tx, err := w.pg.Owner.Begin(t.Context())
		must(t, err)
		defer func() { _ = tx.Rollback(t.Context()) }()
		_, err = tx.Exec(t.Context(), "SELECT FROM accounts WHERE id = $1 FOR UPDATE", ana.wallet)
		must(t, err)
		done := make(chan struct{})
		go func() {
			defer close(done)
			together(len(answers), func(i int) { answers[i] = w.ask(t, ana, key, ana.wallet, 700) })
		}()
		eventually(t, "three requests wait", func() bool {
			return w.text(t, "SELECT (count(*) >= 3)::text FROM pg_locks WHERE NOT granted") == "true"
		})
		must(t, tx.Commit(t.Context()))
		<-done
		replayed := 0
		for _, a := range answers {
			if a.status != http.StatusAccepted || a.Id != answers[0].Id {
				t.Errorf("got %d %s, want deposit %s", a.status, a.raw, answers[0].Id)
			}
			if a.header.Get("Idempotent-Replayed") == "true" {
				replayed++
			}
		}
		if replayed != len(answers)-1 {
			t.Errorf("%d answers say they are a repetition", replayed)
		}
	})

	t.Run("refused", func(t *testing.T) {
		for name, tc := range map[string]struct {
			key, body, code string
			status          int
			fields          []string
		}{
			"nothing":           {body: `{}`, status: 422, code: "validation_failed", fields: []string{"amount_cents", "wallet_id"}},
			"zero":              {body: `{"wallet_id":"%s","amount_cents":0}`, status: 422, code: "validation_failed", fields: []string{"amount_cents"}},
			"negative":          {body: `{"wallet_id":"%s","amount_cents":-1}`, status: 422, code: "validation_failed", fields: []string{"amount_cents"}},
			"above the most":    {body: `{"wallet_id":"%s","amount_cents":1000001}`, status: 422, code: "validation_failed", fields: []string{"amount_cents"}},
			"fraction":          {body: `{"wallet_id":"%s","amount_cents":10.5}`, status: 422, code: "validation_failed", fields: []string{"amount_cents"}},
			"text":              {body: `{"wallet_id":"%s","amount_cents":"10"}`, status: 422, code: "validation_failed", fields: []string{"amount_cents"}},
			"no key":            {key: "none", body: `{"wallet_id":"%s","amount_cents":10}`, status: 400, code: "invalid_request"},
			"malformed key":     {key: "x", body: `{"wallet_id":"%s","amount_cents":10}`, status: 400, code: "invalid_request"},
			"nobody's wallet":   {body: `{"wallet_id":"` + uuid.NewString() + `","amount_cents":10}`, status: 404, code: "not_found", fields: []string{"wallet_id"}},
			"another's wallet":  {body: `{"wallet_id":"` + bia.wallet.String() + `","amount_cents":10}`, status: 404, code: "not_found", fields: []string{"wallet_id"}},
			"provider's wallet": {body: `{"wallet_id":"00000000-0000-0000-0000-000000000001","amount_cents":10}`, status: 404, code: "not_found", fields: []string{"wallet_id"}},
		} {
			key := tc.key
			switch key {
			case "":
				key = uuid.NewString()
			case "none":
				key = ""
			}
			w.call(t, ana, http.MethodPost, "", key, strings.Replace(tc.body, "%s", ana.wallet.String(), 1)).wants(t, name, tc.status, tc.code, tc.fields...)
		}
	})

	t.Run("frozen wallet", func(t *testing.T) {
		wallet, key := coretest.Wallet(t, w.pg, ana.id), uuid.New()
		before := w.ask(t, ana, key, wallet, 10)
		// O bloqueio ainda não confirmado: o pedido espera por ele, em vez de esbarrar no gatilho do banco e dar 500.
		tx, err := w.pg.Owner.Begin(t.Context())
		must(t, err)
		defer func() { _ = tx.Rollback(t.Context()) }()
		w.freeze(t, tx, admin.ID, wallet)
		late := make(chan answer)
		go func() { late <- w.ask(t, ana, uuid.New(), wallet, 10) }()
		eventually(t, "the request waits for the wallet", func() bool {
			return w.text(t, "SELECT count(*)::text FROM pg_locks WHERE NOT granted") == "1"
		})
		must(t, tx.Commit(t.Context()))
		(<-late).wants(t, "frozen while it waited", 422, "wallet_frozen")
		w.ask(t, ana, uuid.New(), wallet, 10).wants(t, "frozen", 422, "wallet_frozen")
		if again := w.ask(t, ana, key, wallet, 10); again.status != http.StatusAccepted || again.Id != before.Id {
			t.Errorf("a repetition comes before the wallet: got %d %s", again.status, again.raw)
		}
	})
	coretest.WantReconciled(t, w.pg)
}

func TestDailyDepositLimit(t *testing.T) {
	w := start(t)

	ana, key := w.person(t), uuid.New()
	w.request(t, ana, 999_999)
	w.ask(t, ana, key, ana.wallet, 2).wants(t, "one cent above", 422, "daily_deposit_limit_exceeded")
	if a := w.ask(t, ana, key, ana.wallet, 1); a.status != http.StatusAccepted { // a recusa não gastou a chave nem o teto
		t.Errorf("the last cent: got %d %s", a.status, a.raw)
	}
	w.ask(t, ana, uuid.New(), ana.wallet, 1).wants(t, "nothing left", 422, "daily_deposit_limit_exceeded")
	w.ask(t, ana, uuid.New(), uuid.New(), 1).wants(t, "the wallet comes first", 404, "not_found", "wallet_id")

	// De duas carteiras: a trava da carteira esconderia a falta da soma.
	bia := w.person(t)
	wallets := []uuid.UUID{bia.wallet, coretest.Wallet(t, w.pg, bia.id)}
	codes := make([]string, 20)
	together(len(codes), func(i int) {
		a := w.ask(t, bia, uuid.New(), wallets[i%2], 150_000)
		codes[i] = fmt.Sprint(a.status, a.Problem.Code)
	})
	slices.Sort(codes)
	if accepted := slices.Index(codes, "422daily_deposit_limit_exceeded"); accepted != 6 || codes[0] != "202" || codes[5] != "202" || codes[19] != codes[6] {
		t.Errorf("got %v, want 6 accepted and 14 above the limit", codes)
	}
	coretest.WantReconciled(t, w.pg)
}

func TestReadDeposits(t *testing.T) {
	w := start(t)
	ana, bia := w.person(t), w.person(t)
	if a := w.call(t, bia, http.MethodGet, "", "", ""); a.status != 200 || !strings.Contains(a.raw, `"items":[]`) || a.List.NextCursor != nil {
		t.Errorf("no deposits: got %d %s", a.status, a.raw)
	}
	key := uuid.New()
	ids := []uuid.UUID{w.ask(t, ana, key, ana.wallet, 100).Id}
	for range 4 {
		ids = append(ids, w.request(t, ana, 100))
	}
	of := w.request(t, bia, 100)
	slices.Reverse(ids) // do mais novo para o mais antigo

	var got []uuid.UUID
	for path := "?limit=2"; path != ""; {
		a := w.call(t, ana, http.MethodGet, path, "", "")
		for _, d := range a.List.Items {
			got = append(got, d.Id)
		}
		if path = ""; a.List.NextCursor != nil {
			path = "?limit=2&cursor=" + *a.List.NextCursor
		}
	}
	if !slices.Equal(got, ids) {
		t.Errorf("got %v\nwant %v", got, ids)
	}
	if a := w.call(t, ana, http.MethodGet, "?idempotency_key="+key.String(), "", ""); len(a.List.Items) != 1 || a.List.Items[0].Id != ids[4] {
		t.Errorf("by key: got %s", a.raw)
	}
	if a := w.call(t, bia, http.MethodGet, "?idempotency_key="+key.String(), "", ""); a.status != 200 || len(a.List.Items) != 0 {
		t.Errorf("the key of another person: got %d %s", a.status, a.raw)
	}
	w.call(t, ana, http.MethodGet, "?cursor=x", "", "").wants(t, "cursor", 422, "validation_failed", "cursor")

	another, none := w.call(t, ana, http.MethodGet, "/"+of.String(), "", ""), w.call(t, ana, http.MethodGet, "/"+uuid.NewString(), "", "")
	another.wants(t, "another's", 404, "not_found")
	none.wants(t, "nobody's", 404, "not_found")

	// O endereço de pagamento só aparece para quem pediu, e só enquanto serve.
	work(t, w.worker)
	w.until(t, of, "awaiting_payment")
	url := w.text(t, "SELECT payment_url FROM deposits WHERE id = $1", of)
	if a := w.call(t, bia, http.MethodGet, "/"+of.String(), "", ""); a.PaymentUrl == nil || *a.PaymentUrl != url || a.TransactionId != nil {
		t.Errorf("awaiting: got %s", a.raw)
	}
	if a := w.call(t, ana, http.MethodGet, "/"+of.String(), "", ""); a.status != 404 || strings.Contains(a.raw, "/pay/") {
		t.Errorf("to another person: got %d", a.status)
	}
	w.provider.Settle(t, of, "paid")
	w.send(t, w.provider.Webhook(t, of))
	w.until(t, of, "credited")
	transaction := w.text(t, "SELECT id::text FROM transactions WHERE deposit_id = $1", of)
	if a := w.call(t, bia, http.MethodGet, "/"+of.String(), "", ""); a.PaymentUrl != nil || a.TransactionId == nil || a.TransactionId.String() != transaction {
		t.Errorf("credited: got %s, want transaction %s", a.raw, transaction)
	}
}

// Regra 13: só o core_worker cria o movimento, mesmo que outro processo seja invadido.
func TestOnlyTheWorkerCredits(t *testing.T) {
	w := start(t)
	id := w.request(t, w.person(t), 1500)
	for _, role := range []string{"core_api", "core_admin"} {
		pool := w.pg.Pool(t, db.Config{Role: role})
		if _, err := pool.Exec(t.Context(), "UPDATE deposits SET status = 'credited' WHERE id = $1", id); err == nil || !strings.Contains(err.Error(), "42501") {
			t.Errorf("%s marks as credited: %v, want 42501", role, err)
		}
		err := db.InTx(t.Context(), pool, func(tx pgx.Tx) error {
			_, err := ledger.CreditDeposit(t.Context(), tx, id, strings.Repeat("a", 32))
			return err
		})
		if err == nil || !strings.Contains(err.Error(), "42501") {
			t.Errorf("%s credits: %v, want 42501", role, err)
		}
	}
	w.want(t, id, "requested", 0, 0)
}
