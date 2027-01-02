package payments_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"flowbank/core/internal/coretest"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/testkit"
)

// Regra 12: um bloqueio no meio de 40 transferências.
func TestFreezeAmongTransfers(t *testing.T) {
	w := newWorld(t, testkit.Postgres(t, "core"))
	ana, bia, admin := w.customer(t, never), w.customer(t, never), coretest.Admin(t, w.pg)
	from, to := w.wallet(t, ana, 4000), w.wallet(t, bia, 0)
	adminPool := w.pg.Pool(t, db.Config{Role: "core_admin", MaxConns: 1})
	// Sem a demora, as 40 poderiam terminar antes de o bloqueio chegar.
	w.exec(t, `CREATE FUNCTION slow_insert() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_sleep(0.01); RETURN NEW; END $$;
		CREATE TRIGGER slow_insert BEFORE INSERT ON transactions FOR EACH ROW EXECUTE FUNCTION slow_insert()`)

	results := make(chan map[string]int, 1)
	go func() {
		results <- together(40, func(int) response { return w.transfer(t, ana, uuid.New(), from, to, 100) })
	}()
	concluded := "SELECT count(*) FROM transactions WHERE source_account_id = $1 AND type = 'transfer' AND status = 'completed'"
	for deadline := time.Now().Add(10 * time.Second); scan[int](t, w.pg, concluded, from) < 5; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the transfers did not begin")
		}
	}
	_, err := adminPool.Exec(t.Context(), `INSERT INTO admin_actions (kind, target_wallet_id, reason, requested_by, trace_id)
		VALUES ('freeze_wallet', $1, 'teste', $2, repeat('0', 32))`, from, admin.ID)
	must(t, err)

	got := <-results
	done, refused := got["201"], got["422 wallet_frozen"]
	if done == 0 || refused == 0 || done+refused != 40 {
		t.Errorf("got %v, want 40 answers, some 201 and some 422 wallet_frozen", got)
	}
	// Não serve decided_at do ato: é marcado antes de o bloqueio esperar pela carteira.
	if late := scan[int](t, w.pg, concluded+" AND created_at > (SELECT frozen_at FROM accounts WHERE id = $1)", from); late != 0 {
		t.Errorf("%d transfers concluded after the freeze", late)
	}
	// Bloqueada não envia, mas recebe.
	transaction(t, w.transfer(t, bia, uuid.New(), to, from, 100))
	w.wantBalance(t, from, 4000-100*int64(done)+100)
	coretest.WantReconciled(t, w.pg)
}
