package payments_test

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"flowbank/core/internal/appapi"
	"flowbank/pkg/testkit"
)

const provider = "00000000-0000-0000-0000-000000000001"

func TestWallets(t *testing.T) {
	w := newWorld(t, testkit.Postgres(t, "core"))
	ana, bia := w.customer(t, never), w.customer(t, never)
	list := func(who customer) []appapi.Wallet {
		t.Helper()
		return decode[struct{ Items []appapi.Wallet }](t, w.call(t, who, "GET", "/wallets", ""), http.StatusOK).Items
	}

	if res := w.call(t, ana, "GET", "/wallets", ""); strings.TrimSpace(string(res.body)) != `{"items":[]}` {
		t.Errorf("without wallets: %d %s", res.status, res.body)
	}

	var created []uuid.UUID
	for _, tc := range []struct{ name, want string }{
		{"  Viagem  ", "Viagem"}, {"Viagem", "Viagem"}, {strings.Repeat("😀", 50), strings.Repeat("😀", 50)},
	} {
		got := decode[appapi.Wallet](t, w.call(t, ana, "POST", "/wallets", fmt.Sprintf(`{"name":%q}`, tc.name)), http.StatusCreated)
		if got.Name != tc.want || got.BalanceCents != 0 || got.Frozen || got.CreatedAt.IsZero() {
			t.Errorf("created %+v, want an empty %q", got, tc.want)
		}
		created = append(created, got.Id)
	}
	for _, body := range []string{`{}`, `{"name":null}`, `{"name":"   "}`, `{"name":"a\u0000b"}`, `{"name":"a\nb"}`, `{"name":7}`,
		`{"name":"` + strings.Repeat("a", 51) + `"}`} {
		wantProblem(t, body, w.call(t, ana, "POST", "/wallets", body), http.StatusUnprocessableEntity, "validation_failed", "name")
	}

	w.exec(t, "UPDATE accounts SET frozen_at = now() WHERE id = $1", created[1])
	hers := w.wallet(t, bia, 1234)
	wallets := list(ana)
	if got := ids(wallets); !slices.Equal(got, created) || wallets[0].Frozen || !wallets[1].Frozen {
		t.Errorf("listed %+v, want %v with only the second frozen", wallets, created)
	}
	if got := list(bia); len(got) != 1 || got[0].Id != hers || got[0].BalanceCents != 1234 {
		t.Errorf("listed %+v, want only %s with 1234", got, hers)
	}

	if got := decode[appapi.Wallet](t, w.call(t, bia, "GET", "/wallets/"+hers.String(), ""), http.StatusOK); got.Id != hers || got.BalanceCents != 1234 {
		t.Errorf("got %+v", got)
	}
	for what, id := range map[string]string{"of another": created[0].String(), "unknown": uuid.NewString(), "provider": provider} {
		wantProblem(t, what, w.call(t, bia, "GET", "/wallets/"+id, ""), http.StatusNotFound, "not_found")
	}
	wantProblem(t, "malformed id", w.call(t, bia, "GET", "/wallets/x", ""), http.StatusBadRequest, "invalid_request")
	wantProblem(t, "without a session", w.call(t, customer{}, "GET", "/wallets", ""), http.StatusUnauthorized, "unauthenticated")
}

func ids(wallets []appapi.Wallet) (ids []uuid.UUID) {
	for _, w := range wallets {
		ids = append(ids, w.Id)
	}
	return ids
}

func TestRecipient(t *testing.T) {
	w := newWorld(t, testkit.Postgres(t, "core"))
	ana, bia := w.customer(t, never), w.customer(t, never)
	hers := w.wallet(t, bia, 0)
	w.exec(t, "UPDATE accounts SET frozen_at = now() WHERE id = $1", hers) // quem envia não fica sabendo do bloqueio

	res := w.call(t, ana, "GET", "/recipients/"+hers.String(), "")
	if want := fmt.Sprintf(`{"display_name":%q,"wallet_id":%q}`, bia.Name, hers); res.status != http.StatusOK || strings.TrimSpace(string(res.body)) != want {
		t.Errorf("got %d %s, want 200 %s", res.status, res.body, want) // nada além do nome
	}
	// A que não acha também conta: sem isso, daria para procurar carteiras sem limite.
	for i := range 59 {
		id := uuid.NewString()
		if i == 0 {
			id = provider
		}
		if res := w.call(t, ana, "GET", "/recipients/"+id, ""); res.status != http.StatusNotFound {
			t.Fatalf("lookup %d: got %d %s, want 404", i+2, res.status, res.body)
		}
	}
	res = w.call(t, ana, "GET", "/recipients/"+hers.String(), "")
	wantProblem(t, "lookup 61", res, http.StatusTooManyRequests, "rate_limited")
	if res.header.Get("Retry-After") == "" {
		t.Error("no Retry-After")
	}
	if res := w.call(t, bia, "GET", "/recipients/"+hers.String(), ""); res.status != http.StatusOK { // o limite é por pessoa
		t.Errorf("another person: got %d %s, want 200", res.status, res.body)
	}
}
