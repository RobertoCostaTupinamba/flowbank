package deposits_test

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"flowbank/core/internal/coretest"
	"flowbank/core/internal/deposits"
	"flowbank/core/internal/deposits/providerclient"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/platform/tlsconf"
	"flowbank/pkg/testkit"
)

// Uma linha para cada uma da tabela de situações do depósito. Assinatura e prazo do aviso estão em TestWebhook.
func TestSituations(t *testing.T) {
	w := start(t)
	work(t, w.worker)
	settled := func(t *testing.T, id uuid.UUID, status providerclient.ChargeStatus) coretest.Webhook {
		t.Helper()
		w.provider.Settle(t, id, status)
		return w.provider.Webhook(t, id)
	}

	t.Run("paid", func(t *testing.T) {
		id := w.charged(t, w.person(t), 1500)
		webhook := settled(t, id, "paid")
		w.send(t, webhook)
		w.treated(t, webhook, "processed")
		w.want(t, id, "credited", 1, 1500)
		// Um só trace, do pedido ao crédito.
		if got := w.text(t, "SELECT (d.trace_id = t.trace_id)::text FROM deposits d JOIN transactions t ON t.deposit_id = d.id WHERE d.id = $1", id); got != "true" {
			t.Error("the transaction is not in the trace of its request")
		}
	})
	t.Run("repeated webhook", func(t *testing.T) {
		id := w.charged(t, w.person(t), 1500)
		first := settled(t, id, "paid")
		w.send(t, first)
		w.treated(t, first, "processed")
		w.send(t, first)
		other := w.provider.Webhook(t, id)
		w.send(t, other)
		w.treated(t, other, "processed")
		w.want(t, id, "credited", 1, 1500)
	})
	for _, early := range []providerclient.ChargeStatus{"expired", "declined"} {
		t.Run("paid after "+string(early), func(t *testing.T) {
			id := w.charged(t, w.person(t), 1500)
			w.send(t, settled(t, id, early))
			w.until(t, id, string(early))
			w.want(t, id, string(early), 0, 0)
			w.send(t, settled(t, id, "paid"))
			w.until(t, id, "credited")
			w.want(t, id, "credited", 1, 1500)
		})
		t.Run(string(early)+" after paid", func(t *testing.T) {
			id := w.charged(t, w.person(t), 1500)
			w.send(t, settled(t, id, "paid"))
			w.until(t, id, "credited")
			late := settled(t, id, early)
			w.send(t, late)
			w.treated(t, late, "processed")
			w.want(t, id, "credited", 1, 1500)
		})
	}
	// Sem pagamento, a primeira das duas fica: a segunda seria outro evento para a auditoria e outro aviso à pessoa.
	for first, late := range map[providerclient.ChargeStatus]providerclient.ChargeStatus{"declined": "expired", "expired": "declined"} {
		t.Run(string(late)+" after "+string(first), func(t *testing.T) {
			id := w.charged(t, w.person(t), 1500)
			events := func() string {
				return w.text(t, "SELECT count(*)::text FROM outbox_events WHERE type = 'core.deposit.changed.v1' AND data->>'id' = $1", id.String())
			}
			w.send(t, settled(t, id, first))
			w.until(t, id, string(first))
			before := events()
			webhook := settled(t, id, late)
			w.send(t, webhook)
			w.treated(t, webhook, "processed")
			w.want(t, id, string(first), 0, 0)
			if after := events(); before != "3" || after != before { // pedido, cobrança e a primeira situação
				t.Errorf("events went from %s to %s, want 3 and no new one", before, after)
			}
		})
	}
	t.Run("webhook before the charge is stored", func(t *testing.T) {
		w.provider.Silence() // cria a cobrança e não conta
		defer w.provider.Answer()
		id := w.request(t, w.person(t), 1500)
		eventually(t, "the charge exists", func() bool { _, exists := w.provider.Charge(id); return exists })
		w.want(t, id, "requested", 0, 0)
		w.send(t, settled(t, id, "paid"))
		w.until(t, id, "credited")
		w.want(t, id, "credited", 1, 1500)
	})
	t.Run("another amount", func(t *testing.T) {
		for _, cents := range []int64{1499, 1501} {
			id := w.charged(t, w.person(t), 1500)
			w.provider.Lie(t, id, cents)
			w.send(t, settled(t, id, "paid"))
			w.until(t, id, "under_review")
			if got := w.text(t, "SELECT provider_amount_cents::text FROM deposits WHERE id = $1", id); got != fmt.Sprint(cents) {
				t.Errorf("the provider said %s, want %d", got, cents)
			}
			// Nem com o valor certo depois: só um administrador encerra.
			w.provider.Lie(t, id, 1500)
			right := w.provider.Webhook(t, id)
			w.send(t, right)
			w.treated(t, right, "processed")
			w.want(t, id, "under_review", 0, 0)
		}
	})
	t.Run("closed", func(t *testing.T) {
		id := w.charged(t, w.person(t), 1500)
		w.exec(t, "UPDATE deposits SET status = 'under_review' WHERE id = $1", id)
		w.exec(t, "UPDATE deposits SET status = 'closed' WHERE id = $1", id)
		webhook := settled(t, id, "paid")
		w.send(t, webhook)
		w.treated(t, webhook, "processed")
		w.want(t, id, "closed", 0, 0)
	})
	t.Run("unknown reference", func(t *testing.T) {
		webhook := paid(uuid.New(), 1500)
		w.send(t, webhook)
		w.treated(t, webhook, "dead")
	})
	t.Run("frozen in the middle", func(t *testing.T) {
		ana := w.person(t)
		id := w.charged(t, ana, 1500)
		w.freeze(t, w.pg.Owner, coretest.Admin(t, w.pg).ID, ana.wallet)
		w.send(t, settled(t, id, "paid"))
		w.until(t, id, "credited")
		w.want(t, id, "credited", 1, 1500)
	})
	// Os tipos fora do contrato, inclusive a situação que só o core usa, morrem sem mexer no depósito.
	for _, kind := range []string{"charge.other", "charge.lost", "paid"} {
		t.Run("unknown kind of webhook: "+kind, func(t *testing.T) {
			id := w.charged(t, w.person(t), 1500)
			webhook := paid(id, 1500)
			webhook.Type = kind
			w.send(t, webhook)
			w.treated(t, webhook, "dead")
			if got := w.text(t, "SELECT attempts::text FROM webhook_inbox WHERE webhook_id = $1", webhook.ID); got != "8" {
				t.Errorf("dead after %s attempts, want 8", got)
			}
			w.want(t, id, "awaiting_payment", 0, 0)
		})
	}
}

// O aviso nunca chega: só a consulta diz o que houve.
func TestQueryWithoutWebhook(t *testing.T) {
	w := start(t)
	t.Setenv("PROVIDER_POLL_FAST", "30ms")
	work(t, w.worker)
	for status, want := range map[providerclient.ChargeStatus]string{"paid": "credited", "declined": "declined", "expired": "expired", "returned": "under_review"} {
		id := w.charged(t, w.person(t), 1500)
		w.provider.Settle(t, id, status)
		w.until(t, id, want)
		if want == "credited" {
			w.want(t, id, want, 1, 1500)
		} else {
			w.want(t, id, want, 0, 0)
		}
	}
	lied := w.charged(t, w.person(t), 1500)
	w.provider.Lie(t, lied, 9500)
	w.provider.Settle(t, lied, "paid")
	w.until(t, lied, "under_review")
	w.want(t, lied, "under_review", 0, 0)

	pending := w.charged(t, w.person(t), 1500)
	lost := w.request(t, w.person(t), 1500)
	w.until(t, lost, "awaiting_payment")
	w.provider.Silence() // o provedor fora do ar: o core espera e nunca declara nada por conta própria
	time.Sleep(300 * time.Millisecond)
	w.want(t, pending, "awaiting_payment", 0, 0)
	w.provider.Answer()
	w.provider.Settle(t, pending, "paid")
	w.until(t, pending, "credited")
}

// strange responde no lugar do provedor, com o certificado dele, o que o provedor falso não sabe responder.
func strange(t *testing.T, answer http.HandlerFunc) {
	t.Helper()
	server := httptest.NewUnstartedServer(answer)
	var err error
	server.TLS, err = tlsconf.Server("provider", "core-worker-client")
	must(t, err)
	server.StartTLS()
	t.Cleanup(server.Close)
	_, port, _ := strings.Cut(server.Listener.Addr().String(), ":")
	t.Setenv("PROVIDER_URL", "https://localhost:"+port+"/v1")
}

func TestChargeTheProviderDoesNotKnow(t *testing.T) {
	w := start(t)
	t.Setenv("PROVIDER_POLL_FAST", "30ms")
	id := w.request(t, w.person(t), 1500)
	w.exec(t, "UPDATE deposits SET status = 'awaiting_payment', provider_charge_id = 'ch_lost' WHERE id = $1", id)

	// O 404 de um caminho errado do provedor é igual ao de uma cobrança desconhecida: com o endereço sem /v1, todo
	// depósito iria para análise. Por isso o core-worker não sobe.
	t.Run("another 404", func(t *testing.T) {
		strange(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"title":"Não encontrado.","status":404,"code":"not_found"}`))
		})
		t.Setenv("PROVIDER_URL", strings.TrimSuffix(os.Getenv("PROVIDER_URL"), "/v1"))
		if _, err := deposits.Loops(w.worker, nil); err == nil {
			t.Error("the worker starts without /v1 in the address and would send every deposit to review")
		}
	})
	// Um 404 de quem não é o provedor não prova nada e não pode condenar o depósito.
	t.Run("404 of someone else", func(t *testing.T) {
		var asked atomic.Int32
		strange(t, func(w http.ResponseWriter, _ *http.Request) {
			asked.Add(1)
			http.Error(w, "404 page not found", http.StatusNotFound)
		})
		stop := work(t, w.worker)
		eventually(t, "two queries", func() bool { return asked.Load() >= 2 })
		stop()
		w.want(t, id, "awaiting_payment", 0, 0)
	})
	work(t, w.worker)
	w.until(t, id, "under_review")
	w.want(t, id, "under_review", 0, 0)
}

// logged guarda o que vai para o log até o fim do teste. Leia só com os laços parados.
func logged(t *testing.T) *strings.Builder {
	logs, before := &strings.Builder{}, slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })
	return logs
}

func TestChargeAnswersThatAreNotAccepted(t *testing.T) {
	w := start(t)
	id := w.request(t, w.person(t), 1500)
	logs := logged(t)
	const page = "http://provider.localhost:18090/pay/"
	charge := func(id uuid.UUID, cents int64, charge, url string) string {
		return fmt.Sprintf(`{"id":%q,"reference":%q,"amount_cents":%d,"status":"pending","settled_at":null,"payment_url":%q}`, charge, id, cents, url)
	}
	for name, body := range map[string]string{
		"script":            charge(id, 1500, "ch_1", "javascript:alert(1)//"+page),
		"another site":      charge(id, 1500, "ch_1", "https://outro.example/pay/x"),
		"another user":      charge(id, 1500, "ch_1", "http://provider.localhost:18090@outro.example/pay/x"),
		"another port":      charge(id, 1500, "ch_1", "http://provider.localhost:180900/pay/x"),
		"another page":      charge(id, 1500, "ch_1", "http://provider.localhost:18090/payx"),
		"no address":        charge(id, 1500, "ch_1", ""),
		"another reference": charge(uuid.New(), 1500, "ch_1", page+"x"),
		"another amount":    charge(id, 1501, "ch_1", page+"x"),
		"no id":             charge(id, 1500, "", page+"x"),
		"id of 20 KB":       charge(id, 1500, strings.Repeat("x", 20<<10), page+"x"),
		"endless":           `{"id":"` + strings.Repeat("x", 1<<20),
		"not JSON":          page + "x",
	} {
		t.Run(name, func(t *testing.T) {
			var asked atomic.Int32
			strange(t, func(w http.ResponseWriter, _ *http.Request) {
				asked.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprint(w, body)
			})
			w.exec(t, "UPDATE deposits SET attempts = 0, next_check_at = now() WHERE id = $1", id)
			stop := work(t, w.worker)
			eventually(t, "two attempts", func() bool { return asked.Load() >= 2 })
			stop()
			if got := w.text(t, "SELECT concat_ws(' ', status, payment_url, provider_charge_id) FROM deposits WHERE id = $1", id); got != "requested" {
				t.Errorf("got %s, want it to wait", got)
			}
		})
	}
	if got := logs.String(); !strings.Contains(got, id.String()) || strings.Contains(got, "/pay") || strings.Contains(got, "xxxx") {
		t.Errorf("the log has to name the deposit and nothing of the answer: %.2000s", got)
	}
	// Sem nada disso, avança: os casos acima não falharam por outro motivo.
	strange(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprint(w, charge(id, 1500, "ch_1", page+"x")) })
	work(t, w.worker)
	w.until(t, id, "awaiting_payment")
}

func TestRedirectIsNotFollowed(t *testing.T) {
	w := start(t)
	var reached atomic.Int32
	internal := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached.Add(1) }))
	defer internal.Close()
	w.provider.Redirect(internal.URL)
	id := w.request(t, w.person(t), 1500)
	stop := work(t, w.worker)
	eventually(t, "three attempts", func() bool {
		return w.text(t, "SELECT (attempts >= 3)::text FROM deposits WHERE id = $1", id) == "true"
	})
	stop()
	if n := reached.Load(); n != 0 {
		t.Errorf("%d calls reached the address of the redirect", n)
	}
	w.want(t, id, "requested", 0, 0)
	w.provider.Answer()
	work(t, w.worker)
	w.until(t, id, "awaiting_payment")
}

// As esperas de contratos-eventos.md e de operacao.md.
func TestIntervals(t *testing.T) {
	w := start(t)
	t.Setenv("RETRY_BASE", "1s")
	t.Setenv("PROVIDER_POLL_FAST", "2m")
	t.Setenv("PROVIDER_POLL_SLOW", "10m")
	ana := w.person(t)
	near := func(name, query string, id any, want time.Duration) {
		t.Helper()
		var seconds float64
		must(t, w.pg.Owner.QueryRow(t.Context(), "SELECT extract(epoch FROM "+query+" - clock_timestamp())::float8", id).Scan(&seconds))
		if got := time.Duration(seconds * float64(time.Second)); got > want || got < want-5*time.Second {
			t.Errorf("%s: next in %v, want %v", name, got, want)
		}
	}

	w.provider.Redirect("http://localhost:1")
	charges := map[int]time.Duration{3: 8 * time.Second, 8: 256 * time.Second, 9: 5 * time.Minute, 5000: 5 * time.Minute} // 5000: semanas fora do ar
	ids := map[int]uuid.UUID{}
	for attempts := range charges {
		ids[attempts] = w.request(t, ana, 100)
		w.exec(t, "UPDATE deposits SET attempts = $2 WHERE id = $1", ids[attempts], attempts)
	}
	fast := w.request(t, ana, 100)
	var slow uuid.UUID
	coretest.At(t, w.pg, time.Now().Add(-61*time.Minute), func() { slow = w.request(t, ana, 100) })
	w.exec(t, "UPDATE deposits SET status = 'awaiting_payment' WHERE id IN ($1, $2)", fast, slow)
	broken := paid(fast, 100)
	broken.Type = "charge.other"
	w.send(t, broken)
	w.exec(t, "UPDATE webhook_inbox SET attempts = 4")
	stop := work(t, w.worker)
	eventually(t, "everything tried", func() bool {
		return w.text(t, `SELECT ((SELECT count(*) FROM deposits WHERE next_check_at <= clock_timestamp())
			+ (SELECT count(*) FROM webhook_inbox WHERE last_error IS NULL))::text`) == "0"
	})
	stop()
	for attempts, want := range charges {
		near(fmt.Sprintf("charge after %d attempts", attempts), "(SELECT next_check_at FROM deposits WHERE id = $1)", ids[attempts], want)
	}
	near("query in the first hour", "(SELECT next_check_at FROM deposits WHERE id = $1)", fast, 2*time.Minute)
	near("query after it", "(SELECT next_check_at FROM deposits WHERE id = $1)", slow, 10*time.Minute)
	near("webhook after 4 attempts", "(SELECT next_attempt_at FROM webhook_inbox WHERE webhook_id = $1)", broken.ID, 16*time.Second)
}

// Um aviso que derruba o processo oito vezes não é tentado a nona, e não segura os outros.
func TestWebhookThatKeptCrashing(t *testing.T) {
	w := start(t)
	stop := work(t, w.worker)
	id, other := w.charged(t, w.person(t), 1500), w.charged(t, w.person(t), 700)
	stop()
	w.provider.Settle(t, id, "paid")
	w.provider.Settle(t, other, "paid")
	crashing, good := w.provider.Webhook(t, id), w.provider.Webhook(t, other)
	w.send(t, crashing)
	w.exec(t, "UPDATE webhook_inbox SET attempts = 8")
	w.send(t, good)
	work(t, w.worker)
	w.treated(t, crashing, "dead")
	w.until(t, other, "credited")
	w.want(t, id, "awaiting_payment", 0, 0)
}

// Entre receber e processar, o que está guardado pode ter mudado.
func TestSignatureIsCheckedAgain(t *testing.T) {
	w := start(t)
	stop := work(t, w.worker)
	id, old := w.charged(t, w.person(t), 1500), w.charged(t, w.person(t), 700)
	stop()
	w.provider.Settle(t, id, "declined")
	w.provider.Settle(t, old, "paid")
	changed, late := w.provider.Webhook(t, id), w.provider.Webhook(t, old)
	w.send(t, changed)
	w.exec(t, "UPDATE webhook_inbox SET body = replace(convert_from(body, 'UTF8'), 'declined', 'paid')::bytea")
	// O prazo de 5 minutos é só da chegada: guardado, o aviso vale quando o core voltar.
	late.SignedAt = time.Now().Add(-48 * time.Hour)
	late = w.provider.Sign(late)
	w.exec(t, "INSERT INTO webhook_inbox (webhook_id, body, signed_at, signature) VALUES ($1, $2, $3, $4)", late.ID, late.Body, time.Unix(late.SignedAt.Unix(), 0), late.Signature)
	work(t, w.worker)
	w.treated(t, changed, "dead")
	w.want(t, id, "awaiting_payment", 0, 0)
	w.until(t, old, "credited")
}

// Regra 13: o mesmo aviso 20 vezes ao mesmo tempo, vinte avisos do mesmo pagamento, a consulta e dois core-worker.
func TestCreditedOnce(t *testing.T) {
	w := start(t)
	deadlocks := func() string {
		return w.text(t, "SELECT pg_stat_clear_snapshot()::text || deadlocks FROM pg_stat_database WHERE datname = current_database()")
	}
	before, logs := deadlocks(), logged(t)
	t.Setenv("PROVIDER_POLL_FAST", "1ms")
	stop := work(t, w.worker)
	stopOther := work(t, w.pg.Pool(t, db.Config{Role: "core_worker", MaxConns: 8}))
	for range 10 {
		id := w.charged(t, w.person(t), 1500)
		w.provider.Settle(t, id, "paid")
		same := w.provider.Webhook(t, id)
		all := make([]coretest.Webhook, 40)
		for i := range all {
			if all[i] = same; i%2 == 1 {
				all[i] = w.provider.Webhook(t, id)
			}
		}
		together(len(all), func(i int) {
			if status, err := w.provider.Send(t, w.addr, all[i]); err != nil || status != http.StatusNoContent {
				t.Errorf("got %d, %v; want 204", status, err)
			}
		})
		w.until(t, id, "credited")
		for _, webhook := range all {
			w.treated(t, webhook, "processed")
		}
		w.want(t, id, "credited", 1, 1500)
	}
	if after := deadlocks(); after != before {
		t.Errorf("deadlocks went from %s to %s", before, after)
	}
	// O depósito é travado antes de decidir: ninguém chega a esbarrar nas defesas do banco.
	stop()
	stopOther()
	if got := logs.String(); strings.Contains(got, "SQLSTATE") {
		t.Errorf("the workers got in each other's way: %.2000s", got)
	}
}

// O banco aceita 'credited' sem o movimento: é este código que não pode deixar um entrar sem o outro.
func TestCreditIsAllOrNothing(t *testing.T) {
	w := start(t)
	t.Setenv("RETRY_BASE", "200ms")
	w.exec(t, `CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused by the test' USING ERRCODE = 'P0001'; END $$`)
	for name, trigger := range map[string]string{
		"error in the ledger":     "CREATE TRIGGER refuse BEFORE INSERT ON transactions FOR EACH ROW EXECUTE FUNCTION refuse()",
		"error after the debit":   "CREATE TRIGGER refuse BEFORE INSERT ON ledger_entries FOR EACH ROW WHEN (NEW.amount_cents > 0) EXECUTE FUNCTION refuse()",
		"error in the commit":     "CREATE CONSTRAINT TRIGGER refuse AFTER INSERT ON ledger_entries DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION refuse()",
		"error closing the inbox": "CREATE TRIGGER refuse BEFORE UPDATE ON webhook_inbox FOR EACH ROW WHEN (NEW.status = 'processed') EXECUTE FUNCTION refuse()",
	} {
		t.Run(name, func(t *testing.T) {
			stop := work(t, w.worker)
			id := w.charged(t, w.person(t), 1500)
			w.exec(t, trigger)
			table := "transactions"
			for _, other := range []string{"ledger_entries", "webhook_inbox"} {
				if strings.Contains(trigger, " ON "+other) {
					table = other
				}
			}
			w.provider.Settle(t, id, "paid")
			webhook := w.provider.Webhook(t, id)
			w.send(t, webhook)
			eventually(t, "a failure", func() bool {
				return strings.Contains(w.text(t, "SELECT coalesce(last_error, '') FROM webhook_inbox WHERE webhook_id = $1", webhook.ID), "refused by the test")
			})
			w.want(t, id, "awaiting_payment", 0, 0)
			w.exec(t, "DROP TRIGGER refuse ON "+table)
			w.until(t, id, "credited")
			w.treated(t, webhook, "processed")
			w.want(t, id, "credited", 1, 1500)
			stop()
		})
	}
}

// O banco gravou e a resposta do COMMIT se perdeu: tenta de novo e não credita de novo.
func TestLostCommitAnswer(t *testing.T) {
	w := start(t)
	proxy, logs := testkit.Proxy(t, w.pg.Addr()), logged(t)
	stop := work(t, w.worker)
	id := w.charged(t, w.person(t), 1500)
	stop()
	w.provider.Settle(t, id, "paid")
	webhook := w.provider.Webhook(t, id)
	w.send(t, webhook)
	through := w.pg.Pool(t, db.Config{Role: "core_worker", Host: proxy.Addr(), MaxConns: 8})
	lost := w.pg.SwallowCommit(t, proxy, "transactions")
	// Só o laço dos avisos passa pelo proxy: é a primeira resposta a passar que some.
	loops, err := deposits.Loops(through, nil)
	must(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = loops[1].Run(ctx)
	}()
	defer func() { cancel(); <-done }()
	select {
	case <-lost:
	case <-time.After(15 * time.Second):
		t.Fatal("no COMMIT went through the proxy")
	}
	second := w.provider.Webhook(t, id)
	w.send(t, second)
	w.treated(t, second, "processed")
	cancel()
	<-done
	if !strings.Contains(logs.String(), webhook.ID) {
		t.Error("the answer that was lost is not the one of the credit")
	}
	if got := w.text(t, "SELECT concat_ws(' ', status, attempts, last_error) FROM webhook_inbox WHERE webhook_id = $1", webhook.ID); got != "processed 1" {
		t.Errorf("webhook %s, want it to stay processed", got)
	}
	w.want(t, id, "credited", 1, 1500)
}

func TestBadSettings(t *testing.T) {
	coretest.FakeProvider(t)
	for _, setting := range []string{"RETRY_BASE=0", "PROVIDER_POLL_FAST=x", "PROVIDER_POLL_SLOW=-1s", "PROVIDER_PAGE_URL=ftp://x", "WEBHOOK_DESTINATION=a.b",
		"PROVIDER_URL=http://provider:8443/v1", "PROVIDER_URL=x", "PROVIDER_URL=https://user:hunter2@provider/v1",
		"PROVIDER_URL=https://provider:8443", "PROVIDER_URL=https://provider:8443/", "PROVIDER_URL=https://provider:8443/v1/", "PROVIDER_URL=https://provider:8443/v2",
		"PROVIDER_URL=https://provider:8443/v1?x", "PROVIDER_URL=https://provider:8443/v1#"} {
		t.Run(setting, func(t *testing.T) {
			name, value, _ := strings.Cut(setting, "=")
			t.Setenv(name, value)
			if _, err := deposits.Loops(nil, nil); err == nil || !strings.Contains(err.Error(), name) || strings.Contains(err.Error(), "hunter2") {
				t.Errorf("got %v, want an error that names %s", err, name)
			}
		})
	}
	if _, err := deposits.Loops(nil, nil); err != nil {
		t.Errorf("with the defaults: %v", err)
	}
}
