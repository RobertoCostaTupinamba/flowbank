package notifications_test

import (
	"testing"

	"flowbank/core/internal/coretest"
	"flowbank/pkg/testkit"
)

// Só o processo de verdade percebe se core.go deixar de ligar o leitor.
func TestReaderInTheWorker(t *testing.T) {
	pg := testkit.Postgres(t, "core")
	testkit.NATS(t)
	provider := coretest.FakeProvider(t)
	ana := coretest.Customer(t, pg)
	coretest.Fund(t, pg, coretest.Wallet(t, pg, ana.ID), 100)
	coretest.Process(t, pg, "worker", "PROVIDER_URL="+provider.URL).Ready(t)

	eventually(t, "the deposit notice", func() bool {
		var n int
		if err := pg.Owner.QueryRow(t.Context(), "SELECT count(*) FROM notifications WHERE user_id = $1 AND kind = 'deposit_credited'", ana.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n == 1
	})
}
