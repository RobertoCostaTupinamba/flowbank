package payments_test

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"flowbank/core/internal/appapi"
	"flowbank/core/internal/coretest"
	"flowbank/core/internal/payments"
	"flowbank/core/internal/session"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/platform/telemetry"
	"flowbank/pkg/testkit"
)

func TestTransfer(t *testing.T) {
	w := newWorld(t, testkit.Postgres(t, "core"))
	t.Run("concluded", w.concluded)
	t.Run("same key", w.sameKey)
	t.Run("validation", w.validation)
	t.Run("not found", w.notFound)
	t.Run("rejected", w.rejected)
	t.Run("above the ceiling", w.aboveCeiling)
	t.Run("trace of the request", w.traced)
	t.Run("session that ends during the transfer", w.sessionEnds)
	t.Run("limit lowered during the transfer", w.limitLowered)
	coretest.WantReconciled(t, w.pg)
}

func transaction(t *testing.T, res response) appapi.Transaction {
	t.Helper()
	return decode[appapi.Transaction](t, res, http.StatusCreated)
}

// Regra 7: a linha leva ao trace do pedido. Direto no módulo, porque pelo HTTP o trace é sorteado do lado de lá.
func (w *world) traced(t *testing.T) {
	const trace = "4bf92f3577b34da6a3ce929d0e0e4736"
	ana := w.customer(t, never)
	from, to := w.wallet(t, ana, 1000), w.wallet(t, w.customer(t, never), 0)
	h, err := payments.NewAppHandler(w.pool)
	must(t, err)
	ctx := telemetry.WithTraceID(session.NewContext(t.Context(), session.Session{UserID: ana.ID, Audience: "app", Stage: "full"}), trace)
	key := uuid.New()
	_, err = h.CreateTransfer(ctx, appapi.CreateTransferRequestObject{
		Params: appapi.CreateTransferParams{IdempotencyKey: key},
		Body:   &appapi.CreateTransferJSONRequestBody{SourceWalletId: from, DestinationWalletId: to, AmountCents: 10}})
	must(t, err)
	if got := scan[string](t, w.pg, "SELECT trace_id FROM transactions WHERE idempotency_key = $1", key); got != trace {
		t.Errorf("trace_id %s, want the one of the request, %s", got, trace)
	}
}

func (w *world) concluded(t *testing.T) {
	ana, bia := w.customer(t, never), w.customer(t, never)
	from, own, to := w.wallet(t, ana, 1_000_000), w.wallet(t, ana, 0), w.wallet(t, bia, 0)
	w.exec(t, "UPDATE accounts SET frozen_at = now() WHERE id = $1", to) // bloqueada recebe, e quem envia não fica sabendo

	key := uuid.New()
	res := w.post(t, ana, key.String(), order(from, to, 1234, `,"description":"  almoço  ","status":"rejected","initiated_by":"x"`))
	got := transaction(t, res)
	if got.Type != "transfer" || got.Status != "completed" || got.RejectionCode != nil || got.AmountCents != 1234 ||
		got.Description == nil || *got.Description != "almoço" || !got.ReversalRequestable ||
		got.Source.Kind != appapi.OwnWallet || got.Source.WalletId == nil || *got.Source.WalletId != from ||
		got.Destination != (appapi.Party{Kind: appapi.OtherUser, Label: bia.Name}) {
		t.Errorf("got %s", res.body)
	}
	if h := res.header.Values("Idempotent-Replayed"); h != nil {
		t.Errorf("Idempotent-Replayed: %v on the first answer", h)
	}
	w.wantBalance(t, from, 1_000_000-1234)
	w.wantBalance(t, to, 1234)
	if !scan[bool](t, w.pg, `SELECT initiated_by = $2 AND idempotency_key = $3 AND trace_id <> repeat('0', 32)
		AND (SELECT count(*) FROM outbox_events WHERE data->>'id' = t.id::text AND trace_id = t.trace_id) = 1
		FROM transactions t WHERE id = $1`, got.Id, ana.ID, key) {
		t.Error("author, key, trace or event is wrong")
	}
	hash := sha256.Sum256(fmt.Appendf(nil, "transfer\n%s\n%s\n1234\nalmoço", from, to))
	if stored := scan[[]byte](t, w.pg, "SELECT request_hash FROM transactions WHERE id = $1", got.Id); !bytes.Equal(stored, hash[:]) {
		t.Errorf("request_hash %x, want %x", stored, hash)
	}

	for _, blank := range []string{``, `,"description":null`, `,"description":""`, `,"description":"   "`} {
		if got := transaction(t, w.post(t, ana, uuid.NewString(), order(from, to, 1, blank))); got.Description != nil {
			t.Errorf("%q became %q, want null", blank, *got.Description)
		}
	}
	emoji := strings.Repeat("😀", 140)
	if got := transaction(t, w.post(t, ana, uuid.NewString(), order(from, to, 1, `,"description":"`+emoji+`"`))); *got.Description != emoji {
		t.Errorf("got %q", *got.Description)
	}

	// Entre carteiras próprias não há limite, código nem estorno: R$ 9.000,00 de quem não tem segundo fator.
	if got := transaction(t, w.transfer(t, ana, uuid.New(), from, own, 900_000)); got.ReversalRequestable || got.Destination.Kind != appapi.OwnWallet {
		t.Errorf("between own wallets: %+v", got)
	}
	if used := scan[int64](t, w.pg, "SELECT used_cents FROM daily_usage WHERE user_id = $1 AND kind = 'transfer'", ana.ID); used != 1239 {
		t.Errorf("used %d of the limit, want 1239", used)
	}
}

func (w *world) sameKey(t *testing.T) {
	ana, bia := w.customer(t, never), w.customer(t, never)
	from, other, to := w.wallet(t, ana, 1000), w.wallet(t, ana, 0), w.wallet(t, bia, 1000)
	key := uuid.New()
	first := transaction(t, w.post(t, ana, key.String(), order(from, to, 300, `,"description":"x"`)))
	upper := strings.NewReplacer(from.String(), strings.ToUpper(from.String()), to.String(), strings.ToUpper(to.String()))
	for what, body := range map[string]string{
		"equal":     order(from, to, 300, `,"description":"x"`),
		"trimmed":   order(from, to, 300, `,"description":" x "`),
		"uppercase": upper.Replace(order(from, to, 300, `,"description":"x"`)),
	} {
		res := w.post(t, ana, strings.ToUpper(key.String()), body)
		if got := transaction(t, res); got.Id != first.Id || res.header.Get("Idempotent-Replayed") != "true" {
			t.Errorf("%s: got %s, replayed %q; want %s", what, got.Id, res.header.Get("Idempotent-Replayed"), first.Id)
		}
	}
	for what, body := range map[string]string{
		"amount":      order(from, to, 301, `,"description":"x"`),
		"source":      order(other, to, 300, `,"description":"x"`),
		"destination": order(from, other, 300, `,"description":"x"`),
		"description": order(from, to, 300, ""),
		"not found":   order(from, uuid.New(), 300, ""), // antes do 404
	} {
		wantProblem(t, what, w.post(t, ana, key.String(), body), http.StatusUnprocessableEntity, "idempotency_key_reused")
	}
	w.wantRecorded(t, key, 1)
	w.wantBalance(t, from, 700)

	// A chave é de cada pessoa.
	if got := transaction(t, w.transfer(t, bia, key, to, from, 300)); got.Id == first.Id {
		t.Error("Bia got the transfer of Ana")
	}
	w.wantBalance(t, from, 1000)

	// O id de um depósito é a chave do crédito dele, que é outro tipo de movimento: não ocupa a da transferência.
	credited := scan[uuid.UUID](t, w.pg, "SELECT id FROM deposits WHERE wallet_id = $1", from)
	transaction(t, w.transfer(t, ana, credited, from, to, 300))
	w.wantRecorded(t, credited, 2)
	w.wantBalance(t, from, 700)
	transaction(t, w.transfer(t, bia, uuid.New(), to, from, 300))

	// A rejeição também consome a chave, mesmo que agora houvesse saldo.
	key = uuid.New()
	rejection := wantProblem(t, "rejected", w.transfer(t, ana, key, from, to, 1001), http.StatusUnprocessableEntity, "insufficient_funds")
	coretest.Fund(t, w.pg, from, 5000)
	res := w.transfer(t, ana, key, from, to, 1001)
	again := wantProblem(t, "rejected again", res, http.StatusUnprocessableEntity, "insufficient_funds")
	if again.TransactionID != rejection.TransactionID || again.TransactionID == uuid.Nil || again.Title != rejection.Title ||
		res.header.Get("Idempotent-Replayed") != "true" || res.header.Get("Content-Type") != "application/problem+json" {
		t.Errorf("got %+v and %v, want the same as %+v", again, res.header, rejection)
	}
	w.wantBalance(t, from, 6000)
}

func (w *world) validation(t *testing.T) {
	ana, bia := w.customer(t, never), w.customer(t, never)
	from, to := w.wallet(t, ana, 1000), w.wallet(t, bia, 0)
	key := uuid.New()
	amount := func(raw string) string {
		return strings.Replace(order(from, to, 1, ""), `"amount_cents":1`, `"amount_cents":`+raw, 1)
	}
	for _, tc := range []struct {
		body   string
		fields []string
	}{
		{amount("0"), []string{"amount_cents"}},
		{amount("-1"), []string{"amount_cents"}},
		{amount("100000001"), []string{"amount_cents"}},
		{amount("-9223372036854775808"), []string{"amount_cents"}},
		{amount("10.5"), []string{"amount_cents"}},
		{amount("10.0"), []string{"amount_cents"}},
		{amount(`"10"`), []string{"amount_cents"}},
		{amount("9223372036854775808"), []string{"amount_cents"}},
		{amount("null"), []string{"amount_cents"}},
		{order(from, from, 1, ""), []string{"destination_wallet_id"}},
		{order(from, to, 1, `,"description":"`+strings.Repeat("a", 141)+`"`), []string{"description"}},
		{order(from, to, 1, `,"description":"a\u0000b"`), []string{"description"}},
		{`{"description":"a\nb"}`, []string{"source_wallet_id", "destination_wallet_id", "amount_cents", "description"}},
	} {
		wantProblem(t, tc.body, w.post(t, ana, key.String(), tc.body), http.StatusUnprocessableEntity, "validation_failed", tc.fields...)
	}
	good := order(from, to, 1, "")
	for what, res := range map[string]response{
		"no key":        w.call(t, ana, "POST", "/transfers", good),
		"malformed key": w.post(t, ana, "x", good),
		"malformed id":  w.post(t, ana, key.String(), strings.Replace(good, from.String(), "x", 1)),
		"no body":       w.post(t, ana, key.String(), ""),
		"not an object": w.post(t, ana, key.String(), "[]"),
		"key first":     w.post(t, ana, "x", amount("0")), // 400 antes de 422
	} {
		wantProblem(t, what, res, http.StatusBadRequest, "invalid_request")
	}
	w.wantRecorded(t, key, 0)
	transaction(t, w.post(t, ana, key.String(), good)) // e a chave continua livre
}

func (w *world) notFound(t *testing.T) {
	ana, bia := w.customer(t, never), w.customer(t, never)
	mine, hers, settlement := w.wallet(t, ana, 1000), w.wallet(t, bia, 1000), uuid.MustParse(provider)
	key := uuid.New()
	for what, tc := range map[string]struct {
		from, to uuid.UUID
		fields   []string
	}{
		"source of another":   {hers, mine, []string{"source_wallet_id"}},
		"unknown source":      {uuid.New(), mine, []string{"source_wallet_id"}},
		"provider as source":  {settlement, mine, []string{"source_wallet_id"}},
		"unknown destination": {mine, uuid.New(), []string{"destination_wallet_id"}},
		"to the provider":     {mine, settlement, []string{"destination_wallet_id"}},
		"both":                {hers, settlement, []string{"source_wallet_id", "destination_wallet_id"}},
	} {
		wantProblem(t, what, w.transfer(t, ana, key, tc.from, tc.to, 1), http.StatusNotFound, "not_found", tc.fields...)
	}
	w.wantRecorded(t, key, 0)
}

func (w *world) rejected(t *testing.T) {
	ana, bia := w.customer(t, never), w.customer(t, never)
	from, to := w.wallet(t, ana, 1000), w.wallet(t, bia, 0)
	reject := func(code string, cents int64) {
		t.Helper()
		key := uuid.New()
		p := wantProblem(t, code, w.transfer(t, ana, key, from, to, cents), http.StatusUnprocessableEntity, code)
		if !scan[bool](t, w.pg, `SELECT EXISTS (SELECT FROM transactions WHERE id = $1 AND idempotency_key = $2 AND status = 'rejected'
			AND rejection_code = $3 AND initiated_by = $4 AND trace_id IS NOT NULL)`, p.TransactionID, key, code, ana.ID) {
			t.Errorf("%s: transaction %s was not recorded", code, p.TransactionID)
		}
		w.wantBalance(t, from, 1000)
	}
	w.exec(t, "UPDATE users SET daily_limit_cents = 500 WHERE id = $1", ana.ID)
	reject("daily_limit_exceeded", 501)
	reject("insufficient_funds", 1001) // e acima do limite: a primeira que falhar responde
	w.exec(t, "UPDATE accounts SET frozen_at = now() WHERE id = $1", from)
	reject("wallet_frozen", 1001)
	w.exec(t, "UPDATE accounts SET frozen_at = NULL WHERE id = $1", from)
	transaction(t, w.transfer(t, ana, uuid.New(), from, to, 500)) // exatamente no limite
	w.wantBalance(t, from, 500)
	from = w.wallet(t, ana, 1000) // de outra carteira, o limite é o mesmo
	reject("daily_limit_exceeded", 1)
}

func (w *world) aboveCeiling(t *testing.T) {
	const day = 24 * time.Hour
	bia := w.customer(t, never)
	to := w.wallet(t, bia, 0)
	for _, tc := range []struct {
		name    string
		factor  time.Duration // há quanto tempo o segundo fator foi ligado; never, sem
		codeAge time.Duration
		want    string // vazio: conclui
	}{
		{"without a second factor", never, 0, "second_factor_required"},
		{"23 h 59 min", day - time.Minute, 0, "second_factor_too_new"},
		{"too new comes before the code", day - time.Minute, never, "second_factor_too_new"},
		{"24 h", day, 0, ""},
		{"code of 4 min 50 s", 2 * day, 4*time.Minute + 50*time.Second, ""},
		{"code of 6 min", 2 * day, 6 * time.Minute, "step_up_required"},
		{"no code", 2 * day, never, "step_up_required"},
	} {
		var opts []coretest.Option
		if tc.factor != never {
			opts = append(opts, coretest.WithSecondFactor(time.Now().Add(-tc.factor)))
		}
		ana := w.customer(t, tc.codeAge, opts...)
		if tc.factor != never { // pelo relógio do banco
			w.exec(t, "UPDATE second_factors SET confirmed_at = clock_timestamp() - $2::interval WHERE user_id = $1", ana.ID, tc.factor)
		}
		from, key := w.wallet(t, ana, 1_000_000), uuid.New()
		if tc.want == "" {
			transaction(t, w.transfer(t, ana, key, from, to, 100_001))
			continue
		}
		wantProblem(t, tc.name, w.transfer(t, ana, key, from, to, 100_001), http.StatusForbidden, tc.want)
		w.wantRecorded(t, key, 0)
		wantProblem(t, tc.name+", above the limit", w.transfer(t, ana, uuid.New(), from, to, 500_001),
			http.StatusUnprocessableEntity, "daily_limit_exceeded") // não se pede código para o que já seria recusado

		// Até o teto, somando o dia, ninguém precisa de código.
		transaction(t, w.transfer(t, ana, uuid.New(), from, to, 60_000))
		transaction(t, w.transfer(t, ana, uuid.New(), from, to, 40_000))
		wantProblem(t, tc.name+", one more cent", w.transfer(t, ana, uuid.New(), from, to, 1), http.StatusForbidden, tc.want)

		if tc.want == "step_up_required" { // com o código, a mesma chave conclui
			w.exec(t, "UPDATE sessions SET strong_auth_at = clock_timestamp() WHERE user_id = $1", ana.ID)
			transaction(t, w.transfer(t, ana, key, from, to, 100_001))
			w.wantRecorded(t, key, 1)
			// E a repetição não pede outro.
			w.exec(t, "UPDATE sessions SET strong_auth_at = NULL WHERE user_id = $1", ana.ID)
			transaction(t, w.transfer(t, ana, key, from, to, 100_001))
		}
	}

	// Um segundo fator pedido e ainda sem código não conta.
	ana := w.customer(t, never)
	w.exec(t, "INSERT INTO second_factors (user_id, pending_ciphertext, pending_expires_at) VALUES ($1, '', now() + interval '10 minutes')", ana.ID)
	wantProblem(t, "pending", w.transfer(t, ana, uuid.New(), w.wallet(t, ana, 200_000), to, 100_001), http.StatusForbidden, "second_factor_required")
}

// Acima do teto, a transferência confere a sessão de novo: ou ela acaba antes, ou a saída espera pelo débito.
func (w *world) sessionEnds(t *testing.T) {
	bia := w.customer(t, never)
	to := w.wallet(t, bia, 0)
	for _, tc := range []struct {
		name string
		end  func(pgx.Tx, session.Session) error
	}{
		{"log out", func(tx pgx.Tx, s session.Session) error { return session.Revoke(t.Context(), tx, s) }},
		{"new token", func(tx pgx.Tx, s session.Session) error {
			_, err := session.Rotate(t.Context(), tx, s, "full", true)
			return err
		}},
	} {
		for _, first := range []string{"ends first", "transfer first"} {
			t.Run(tc.name+", "+first, func(t *testing.T) {
				ana := w.customer(t, 0, coretest.WithSecondFactor(time.Now().Add(-48*time.Hour)))
				from, key := w.wallet(t, ana, 200_000), uuid.New()
				s := session.Session{UserID: ana.ID, Audience: "app", Stage: "full", TokenHash: sha256.Sum256([]byte(ana.cookie.Value))}
				send := func() response { return w.transfer(t, ana, key, from, to, 100_001) }

				if first == "ends first" {
					wallet := w.holdWallet(t, from) // a sessão já foi conferida pela primeira vez
					result := start(send)
					wallet.wait(t)
					tx, err := w.pool.Begin(t.Context())
					must(t, err)
					defer func() { _ = tx.Rollback(t.Context()) }()
					must(t, tc.end(tx, s))
					wallet.release()
					waitFor(t, w.pg, tx.Conn().PgConn().PID())
					must(t, tx.Commit(t.Context()))
					wantProblem(t, "transfer", <-result, http.StatusUnauthorized, "unauthenticated")
					w.wantRecorded(t, key, 0)
					w.wantBalance(t, from, 200_000)
					return
				}

				insert := w.holdInsert(t)
				result := start(send)
				transfer := insert.wait(t)
				ended := make(chan error, 1)
				go func() { ended <- db.InTx(t.Context(), w.pool, func(tx pgx.Tx) error { return tc.end(tx, s) }) }()
				waitFor(t, w.pg, transfer) // a saída espera pelo débito
				insert.release()
				transaction(t, <-result)
				must(t, <-ended)
				w.wantBalance(t, from, 200_000-100_001)
			})
		}
	}
}

// O limite baixa entre a decisão e a gravação: o banco recusa, e a nova tentativa decide com o valor novo.
func (w *world) limitLowered(t *testing.T) {
	for limit, code := range map[int64]string{5000: "", 4999: "daily_limit_exceeded"} { // 5000 ainda cabe
		ana, key := w.customer(t, never), uuid.New()
		from, to := w.wallet(t, ana, 10_000), w.wallet(t, w.customer(t, never), 0)
		insert := w.holdInsert(t)
		result := start(func() response { return w.transfer(t, ana, key, from, to, 5000) })
		insert.wait(t)
		w.exec(t, "SELECT lower_own_limit($1, $2, repeat('a', 32))", ana.ID, limit)
		insert.release()
		if code == "" {
			transaction(t, <-result)
			w.wantBalance(t, from, 5000)
		} else {
			wantProblem(t, "lowered", <-result, http.StatusUnprocessableEntity, code)
			w.wantBalance(t, from, 10_000)
		}
		w.wantRecorded(t, key, 1)
	}
}
