package payments_test

import (
	"net/http"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"

	"flowbank/core/internal/coretest"
	"flowbank/pkg/testkit"
)

// Regra 4, com dois core-api de verdade. Um terceiro, dentro do teste, passaria das 42 conexões do papel, que são as de dois.
func TestSameKeyInTwoProcesses(t *testing.T) {
	w := &world{pg: testkit.Postgres(t, "core")}
	ana, bia := w.customer(t, never), w.customer(t, never)
	from, to, key := w.wallet(t, ana, 1000), w.wallet(t, bia, 0), uuid.New()
	one, two := coretest.Process(t, w.pg, "api"), coretest.Process(t, w.pg, "api")
	one.Ready(t)
	two.Ready(t)

	results := make([]response, 50)
	wantCount(t, "50 equal", together(len(results), func(i int) response {
		results[i] = process([]*coretest.Core{one, two}[i%2]).transfer(t, ana, key, from, to, 300)
		return results[i]
	}), map[string]int{"201": 50})
	if t.Failed() {
		t.FailNow()
	}
	first, firsts := transaction(t, results[0]).Id, 0
	for _, r := range results {
		if got := transaction(t, r).Id; got != first {
			t.Errorf("got transactions %s and %s", first, got)
		}
		if r.header.Get("Idempotent-Replayed") == "" {
			firsts++
		}
	}
	if firsts != 1 {
		t.Errorf("%d answers say they are the first, want 1", firsts)
	}

	one.Kill(t)
	one.Restart(t)
	one.Ready(t)
	if got := transaction(t, process(one).transfer(t, ana, key, from, to, 300)); got.Id != first {
		t.Errorf("after the restart got %s, want %s", got.Id, first)
	}
	w.wantRecorded(t, key, 1)
	w.wantBalance(t, from, 700)
	w.wantBalance(t, to, 300)
	coretest.WantReconciled(t, w.pg)
}

// A tabela "Quedas" de docs/architecture/regras-financeiras.md, nas linhas do core-api.
func TestCrashes(t *testing.T) {
	w := newWorld(t, testkit.Postgres(t, "core"))
	ana, bia := w.customer(t, never), w.customer(t, never)
	to := w.wallet(t, bia, 0)
	c := coretest.Process(t, w.pg, "api", "FAULT=")

	// again repete o pedido e exige exatamente um débito e um evento, tenha a primeira vez gravado ou não.
	again := func(t *testing.T, a api, key, from uuid.UUID, recorded bool) {
		t.Helper()
		w.wantRecorded(t, key, map[bool]int{true: 1}[recorded])
		w.wantBalance(t, from, map[bool]int64{true: 700, false: 1000}[recorded])
		res := a.transfer(t, ana, key, from, to, 300)
		id := transaction(t, res).Id
		if replayed := res.header.Get("Idempotent-Replayed") == "true"; replayed != recorded {
			t.Errorf("replayed: %v, want %v", replayed, recorded)
		}
		w.wantRecorded(t, key, 1)
		w.wantBalance(t, from, 700)
		if events := scan[int](t, w.pg, "SELECT count(*) FROM outbox_events WHERE data->>'id' = $1", id.String()); events != 1 {
			t.Errorf("%d events, want 1", events)
		}
	}

	for _, point := range []string{"api.locked", "api.entries", "api.before_commit", "api.after_commit"} {
		t.Run(point, func(t *testing.T) {
			from, key := w.wallet(t, ana, 1000), uuid.New()
			c.Restart(t, "FAULT="+point+":kill:"+key.String())
			c.Ready(t)
			if res := process(c).transfer(t, ana, key, from, to, 300); res.status != 0 {
				t.Errorf("got %d %s, want no answer", res.status, res.body)
			}
			if status, _ := c.WaitExit(t).Sys().(syscall.WaitStatus); status.Signal() != syscall.SIGKILL {
				t.Fatalf("ended with %v, want the fault to kill it", status)
			}
			c.Restart(t, "FAULT=")
			c.Ready(t)
			again(t, process(c), key, from, point == "api.after_commit")
		})
	}

	t.Run("frozen with the wallets locked", func(t *testing.T) {
		from, key := w.wallet(t, ana, 1000), uuid.New()
		c.Restart(t, "FAULT=api.locked:pause:"+key.String())
		c.Ready(t)
		frozen := start(func() response { return process(c).transfer(t, ana, key, from, to, 300) })
		free := "SELECT count(*) FROM (SELECT FROM accounts WHERE id = $1 FOR UPDATE SKIP LOCKED)"
		for deadline := time.Now().Add(5 * time.Second); scan[int](t, w.pg, free, from) == 1; time.Sleep(2 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("the process did not lock the wallet")
			}
		}
		// Quem espera conclui: o PostgreSQL encerra a sessão parada em 2 s, antes dos 3 s de quem espera.
		begin := time.Now()
		transaction(t, w.transfer(t, ana, uuid.New(), from, to, 1))
		if waited := time.Since(begin); waited < time.Second || waited > 3*time.Second {
			t.Errorf("waited %v, want about 2 s", waited)
		}
		c.Kill(t)
		if res := <-frozen; res.status != 0 {
			t.Errorf("got %d %s from the frozen process", res.status, res.body)
		}
		coretest.Fund(t, w.pg, from, 1) // de volta a R$ 10,00
		again(t, w.api, key, from, false)
	})

	t.Run("answer of the commit lost, then no database", func(t *testing.T) {
		from, key := w.wallet(t, ana, 1000), uuid.New()
		proxy := testkit.Proxy(t, w.pg.Addr())
		c := coretest.Process(t, w.pg, "api", "CORE_DB_HOST="+proxy.Addr())
		c.Ready(t)
		unavailable := func(what string, key uuid.UUID) {
			t.Helper()
			res := process(c).transfer(t, ana, key, from, to, 300)
			wantProblem(t, what, res, http.StatusServiceUnavailable, "temporarily_unavailable")
			if res.header.Get("Retry-After") != "1" {
				t.Errorf("%s: Retry-After %q, want 1", what, res.header.Get("Retry-After"))
			}
		}
		swallowed := w.pg.SwallowCommit(t, proxy, "transactions")
		unavailable("answer lost", key)
		select {
		case <-swallowed:
		default:
			t.Error("nothing was swallowed")
		}
		again(t, process(c), key, from, true)

		from, key = w.wallet(t, ana, 1000), uuid.New()
		proxy.Cut()
		unavailable("no database", key)
		proxy.Restore()
		again(t, process(c), key, from, false)
	})
	coretest.WantReconciled(t, w.pg)
}
