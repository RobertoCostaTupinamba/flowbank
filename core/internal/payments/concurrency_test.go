package payments_test

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"flowbank/core/internal/coretest"
	"flowbank/core/internal/ledger"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/testkit"
)

// together faz n pedidos ao mesmo tempo e conta as respostas por situação e código.
func together(n int, fn func(i int) response) map[string]int {
	results := make([]response, n)
	var running sync.WaitGroup
	for i := range n {
		running.Go(func() { results[i] = fn(i) })
	}
	running.Wait()
	count := map[string]int{}
	for _, r := range results {
		name := fmt.Sprint(r.status)
		if _, rest, found := bytes.Cut(r.body, []byte(`"code":"`)); found {
			code, _, _ := bytes.Cut(rest, []byte(`"`))
			name += " " + string(code)
		}
		count[name]++
	}
	return count
}

func wantCount(t *testing.T, what string, got, want map[string]int) {
	t.Helper()
	if !maps.Equal(got, want) {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}

func TestTogether(t *testing.T) {
	w := newWorld(t, testkit.Postgres(t, "core"))
	t.Run("one wallet to many", w.oneToMany)
	t.Run("daily limit from three wallets", w.limitTogether)
	t.Run("crossed", w.crossed)
	coretest.WantReconciled(t, w.pg)
}

// many são 50 carteiras de outra pessoa.
func (w *world) many(t *testing.T) (wallets [50]uuid.UUID) {
	t.Helper()
	owner := w.customer(t, never)
	for i := range wallets {
		wallets[i] = w.wallet(t, owner, 0)
	}
	return wallets
}

// Regra 3. Com um só destino, a trava dele esconderia a falta da trava da origem.
func (w *world) oneToMany(t *testing.T) {
	ana := w.customer(t, never)
	from, to := w.wallet(t, ana, 1000), w.many(t)
	got := together(len(to), func(i int) response { return w.transfer(t, ana, uuid.New(), from, to[i], 300) })
	wantCount(t, "50 × R$ 3,00 with R$ 10,00", got, map[string]int{"201": 3, "422 insufficient_funds": 47})
	w.wantBalance(t, from, 100)
}

// Regra 11. Com uma carteira só, de um lado ou do outro, a trava dela esconderia a falha.
func (w *world) limitTogether(t *testing.T) {
	const each = 30_000
	to := w.many(t)
	rich := func(codeAge time.Duration) (who customer, from [3]uuid.UUID) {
		who = w.customer(t, codeAge, coretest.WithSecondFactor(time.Now().Add(-48*time.Hour)))
		for i := range from {
			from[i] = w.wallet(t, who, 1_000_000)
		}
		return who, from
	}
	used := func(who customer, times int64) {
		t.Helper()
		if got := scan[int64](t, w.pg, "SELECT used_cents FROM daily_usage WHERE user_id = $1 AND kind = 'transfer'", who.ID); got != times*each {
			t.Errorf("used %d of the limit, want %d", got, times*each)
		}
	}

	ana, from := rich(0)
	got := together(50, func(i int) response { return w.transfer(t, ana, uuid.New(), from[i%3], to[i], each) })
	wantCount(t, "with a recent code", got, map[string]int{"201": 16, "422 daily_limit_exceeded": 34})
	used(ana, 16)

	// Sem nenhuma conferência do Go, quem segura é o banco.
	ana, from = rich(0)
	got = together(50, func(i int) response {
		err := db.InTx(t.Context(), w.pool, func(tx pgx.Tx) error {
			p := ledger.TransferParams{InitiatedBy: ana.ID, SourceID: from[i%3], DestinationID: to[i], AmountCents: each,
				IdempotencyKey: uuid.New(), TraceID: "0123456789abcdef0123456789abcdef"}
			if _, err := ledger.Lock(t.Context(), tx, p.SourceID, p.DestinationID); err != nil {
				return err
			}
			_, err := ledger.Transfer(t.Context(), tx, p)
			return err
		})
		if refused, ok := errors.AsType[*pgconn.PgError](err); ok && refused.Code == "FB001" {
			return response{status: http.StatusUnprocessableEntity}
		} else if err != nil {
			return response{body: []byte(`"code":"` + err.Error() + `"`)}
		}
		return response{status: http.StatusCreated}
	})
	wantCount(t, "without the check in Go", got, map[string]int{"201": 16, "422": 34})
	used(ana, 16)

	ana, from = rich(never)
	got = together(50, func(i int) response { return w.transfer(t, ana, uuid.New(), from[i%3], to[i], each) })
	wantCount(t, "without a recent code", got, map[string]int{"201": 3, "403 step_up_required": 47})
	used(ana, 3)
}

// Regra 5. Só o saldo não basta: as novas tentativas de db.InTx esconderiam os deadlocks.
func (w *world) crossed(t *testing.T) {
	const senders, each = 40, 25 // 1000 ao todo, pelas 20 conexões do core-api
	ana, bia := w.customer(t, never), w.customer(t, never)
	a, b := w.wallet(t, ana, 10_000), w.wallet(t, bia, 10_000)
	before := w.deadlocks(t)
	got := map[string]int{}
	for range each {
		for name, n := range together(senders, func(i int) response {
			if i%2 == 0 {
				return w.transfer(t, ana, uuid.New(), a, b, 3)
			}
			return w.transfer(t, bia, uuid.New(), b, a, 2)
		}) {
			got[name] += n
		}
	}
	wantCount(t, "crossed", got, map[string]int{"201": senders * each})
	w.wantBalance(t, a, 10_000-500*3+500*2)
	w.wantBalance(t, b, 10_000+500*3-500*2)
	if after := w.deadlocks(t); after != before {
		t.Errorf("%d deadlocks", after-before)
	}
}

// deadlocks lê o contador depois de encerrar as conexões do core_api: cada uma só entrega o que contou de tempos em
// tempos ou quando termina.
func (w *world) deadlocks(t *testing.T) int64 {
	t.Helper()
	w.pool.Reset()
	for deadline := time.Now().Add(10 * time.Second); scan[int](t, w.pg, "SELECT count(*) FROM pg_stat_activity WHERE usename = 'core_api'") > 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("connections of core_api are still open")
		}
	}
	return scan[int64](t, w.pg, "SELECT deadlocks FROM pg_stat_database WHERE datname = current_database()")
}

// Vale o dia em que a tentativa começou, na leitura, na recusa e na soma.
func TestMidnightDuringATransfer(t *testing.T) {
	pg := testkit.PostgresNearMidnight(t, "core", 8*time.Second)
	w := newWorld(t, pg)
	ana, bia := w.customer(t, never), w.customer(t, never)
	w.exec(t, "UPDATE users SET daily_limit_cents = 5000 WHERE id = $1", ana.ID)
	from, other, to := w.wallet(t, ana, 10_000), w.wallet(t, ana, 10_000), w.wallet(t, bia, 0)
	transaction(t, w.transfer(t, ana, uuid.New(), from, to, 4000))

	time.Sleep(time.Until(pg.Midnight) - time.Second)
	wallets := w.hold(t, "SELECT FROM accounts WHERE id IN ('"+from.String()+"', '"+other.String()+"') FOR UPDATE")
	tooMuch := start(func() response { return w.transfer(t, ana, uuid.New(), from, to, 2000) })
	fits := start(func() response { return w.transfer(t, ana, uuid.New(), other, to, 1000) })
	for deadline := time.Now().Add(time.Second); ; time.Sleep(2 * time.Millisecond) {
		if scan[int](t, pg, "SELECT count(*) FROM pg_stat_activity WHERE $1::int = ANY(pg_blocking_pids(pid))", wallets.pid) == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the two transfers did not come to wait")
		}
	}
	if !time.Now().Before(pg.Midnight) {
		t.Fatal("the machine is too slow: the transfers began after midnight")
	}
	time.Sleep(time.Until(pg.Midnight) + 300*time.Millisecond)
	wallets.release()
	wantProblem(t, "above the limit of the day before", <-tooMuch, http.StatusUnprocessableEntity, "daily_limit_exceeded")
	before := transaction(t, <-fits)
	after := transaction(t, w.transfer(t, ana, uuid.New(), from, to, 5000)) // o dia novo tem o limite inteiro
	if days := scan[int](t, pg, `SELECT (SELECT business_day FROM transactions WHERE id = $2) - business_day
		FROM transactions WHERE id = $1`, before.Id, after.Id); days != 1 {
		t.Errorf("business days %d apart, want 1", days)
	}
	if got := scan[string](t, pg, "SELECT string_agg(used_cents::text, ' ' ORDER BY day) FROM daily_usage WHERE user_id = $1 AND kind = 'transfer'", ana.ID); got != "5000 5000" {
		t.Errorf("used %s, want 5000 on each day", got)
	}
	coretest.WantReconciled(t, pg)
}
