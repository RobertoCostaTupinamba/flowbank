package identity_test

import (
	"slices"
	"testing"
	"time"

	"flowbank/core/internal/coretest"
	"flowbank/pkg/testkit"
)

// Só o processo de verdade mostra que core.go liga o laço.
func TestWorkerCleans(t *testing.T) {
	pg := testkit.Postgres(t, "core")
	testkit.NATS(t)
	provider := coretest.FakeProvider(t)
	want := addAged(t, pg, coretest.Customer(t, pg).ID, coretest.Admin(t, pg).ID)
	coretest.Process(t, pg, "worker", "PROVIDER_URL="+provider.URL).Ready(t)
	got := aged(t, pg)
	for deadline := time.Now().Add(15 * time.Second); !slices.Equal(got, want) && time.Now().Before(deadline); got = aged(t, pg) {
		time.Sleep(50 * time.Millisecond)
	}
	if !slices.Equal(got, want) {
		t.Errorf("left %q, want %q", got, want)
	}
}
