package administration

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"flowbank/core/internal/coretest"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/testkit"
)

// expireRequest grava o pedido de um ato sobre a carteira ou sobre a pessoa; o outro alvo vai nil.
func expireRequest(t *testing.T, pg *testkit.PG, admin uuid.UUID, kind string, wallet, user any) {
	t.Helper()
	if _, err := pg.Owner.Exec(t.Context(), `INSERT INTO admin_actions (kind, target_wallet_id, target_user_id, reason, requested_by, trace_id)
		VALUES ($1, $2, $3, 'teste', $4, repeat('0', 32))`, kind, wallet, user, admin); err != nil {
		t.Fatal(err)
	}
}

// expireStatuses são as situações dos atos, do pedido mais novo ao mais antigo.
func expireStatuses(t *testing.T, pg *testkit.PG) (got string) {
	t.Helper()
	if err := pg.Owner.QueryRow(t.Context(), "SELECT string_agg(status, ' ' ORDER BY requested_at DESC) FROM admin_actions").Scan(&got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestExpireActions(t *testing.T) {
	pg := testkit.Postgres(t, "core")
	admin, owner := coretest.Admin(t, pg).ID, coretest.Customer(t, pg).ID
	frozen, recent, old := coretest.Wallet(t, pg, owner), coretest.Wallet(t, pg, owner), coretest.Wallet(t, pg, owner)
	// Nesta ordem: um pedido novo já vence os antigos do mesmo tipo, sem o laço.
	expireRequest(t, pg, admin, "freeze_wallet", frozen, nil)
	coretest.At(t, pg, time.Now().Add(-23*time.Hour), func() { expireRequest(t, pg, admin, "unfreeze_wallet", recent, nil) })
	coretest.At(t, pg, time.Now().Add(-25*time.Hour), func() { expireRequest(t, pg, admin, "unfreeze_wallet", old, nil) })

	if err := expireActions(t.Context(), pg.Pool(t, db.Config{Role: "core_worker"})); err != nil {
		t.Fatal(err)
	}
	if got, want := expireStatuses(t, pg), "applied pending expired"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// Só o processo de verdade mostra que core.go liga o laço.
func TestExpireInWorker(t *testing.T) {
	pg := testkit.Postgres(t, "core")
	testkit.NATS(t)
	provider := coretest.FakeProvider(t)
	admin, owner := coretest.Admin(t, pg).ID, coretest.Customer(t, pg).ID
	wallet := coretest.Wallet(t, pg, owner)
	// Dois, de tipos diferentes para um não vencer o outro: a primeira passada leva todos.
	coretest.At(t, pg, time.Now().Add(-25*time.Hour), func() {
		expireRequest(t, pg, admin, "unfreeze_wallet", wallet, nil)
		expireRequest(t, pg, admin, "reset_second_factor", nil, owner)
	})
	coretest.Process(t, pg, "worker", "PROVIDER_URL="+provider.URL).Ready(t)
	const want = "expired expired"
	got := expireStatuses(t, pg)
	for deadline := time.Now().Add(15 * time.Second); got != want && time.Now().Before(deadline); got = expireStatuses(t, pg) {
		time.Sleep(50 * time.Millisecond)
	}
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
