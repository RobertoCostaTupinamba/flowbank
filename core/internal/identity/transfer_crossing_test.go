package identity_test

import (
	"fmt"
	"math/rand/v2"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"flowbank/core/internal/coretest"
)

// Transferências que pedem código travam contas, limite do dia, sessão e, pela chave estrangeira, users. Quem troca a
// credencial trava users, sessões e fator. Tudo ao mesmo tempo, na mesma pessoa, não pode dar impasse nem erro 5xx.
func TestTransferCrossings(t *testing.T) {
	const rounds, cents = 40, 100_001 // cada uma, sozinha, já passa de R$ 1.000,00
	// Quem chega primeiro à fila espera os outros, e dois calculam a senha: em máquina cheia, passaria dos 3 s por comando.
	w := startSlow(t, 8*time.Second) // o mesmo prazo de db.InTx
	to := coretest.Wallet(t, w.PG, coretest.Customer(t, w.PG).ID)
	order := rand.New(rand.NewPCG(1, 1)) //nolint:gosec // só a ordem dos pedidos, sempre a mesma
	before, got := w.deadlocks(t), map[string]int{}
	for round := range rounds {
		p := coretest.Customer(t, w.PG, coretest.WithSecondFactor(time.Now().Add(-48*time.Hour)))
		from := coretest.Wallet(t, w.PG, p.ID)
		coretest.Fund(t, w.PG, from, 3*cents)
		a, b := w.inside(t, fmt.Sprintf("10.13.1.%d", round), p, 0), w.inside(t, fmt.Sprintf("10.13.2.%d", round), p, 0)
		transfer := func(b *browser) answer {
			return b.send(t, http.MethodPost, "/transfers", uuid.NewString(),
				fields{"source_wallet_id": from, "destination_wallet_id": to, "amount_cents": cents})
		}
		calls := []struct {
			name string
			call func() answer
		}{
			{"transfer", func() answer { return transfer(a) }},
			{"transfer", func() answer { return transfer(b) }},
			{"step up", func() answer { return a.stepUp(t, code(p.TOTPSecret, 0)) }},
			{"start", func() answer { return a.begin(t, p.Password, p.RecoveryCodes[0]) }},
			{"password", func() answer { return b.changePassword(t, p.Password, anotherPassword) }},
			{"turn off", func() answer { return b.turnOff(t) }},
			{"end the others", func() answer { return a.do(t, http.MethodDelete, "/sessions/others", nil) }},
		}
		answers := make([]answer, len(calls))
		// Um por um, todos param na linha da pessoa, já conferidos; ao soltá-la, correm juntos. Sem isto, quem calcula a
		// senha chegaria sempre depois de a sessão acabar.
		arrive := make(chan int, len(calls))
		w.holdWhile(t, p.ID, func(holder uint32) {
			defer close(arrive)
			for n, i := range order.Perm(len(calls)) {
				arrive <- i
				w.waitBehind(t, holder, n+1)
			}
		}, func() {
			var all sync.WaitGroup
			for i := range arrive {
				all.Go(func() { answers[i] = calls[i].call() })
			}
			all.Wait()
		})
		var sent int64
		for i, r := range answers {
			got[fmt.Sprintf("%s %d %s", calls[i].name, r.status, r.code)]++
			if r.status >= 500 {
				t.Errorf("round %d: %s: %d %s", round, calls[i].name, r.status, r.raw)
			}
			if calls[i].name == "transfer" && r.status == http.StatusCreated {
				sent += cents
			}
		}
		if left := one[int64](t, w, "SELECT balance_cents FROM accounts WHERE id = $1", from); left != 3*cents-sent {
			t.Errorf("round %d: %d left after sending %d", round, left, sent)
		}
	}
	t.Log(got)
	for _, done := range []string{"transfer 201 ", "step up 200 ", "start 200 ", "password 204 ", "turn off 204 ", "end the others 204 "} {
		if n := got[done]; n == 0 {
			t.Errorf("no %q: it never got past the others", done)
		}
	}
	if n := w.deadlocks(t) - before; n != 0 { // o produto tenta de novo depois de um impasse: só o contador o mostra
		t.Errorf("%d deadlocks", n)
	}
	coretest.WantReconciled(t, w.PG)
}
