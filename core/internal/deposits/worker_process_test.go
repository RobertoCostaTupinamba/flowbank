package deposits_test

import (
	"strings"
	"syscall"
	"testing"

	"flowbank/core/internal/coretest"
	"flowbank/pkg/testkit"
)

func killed(t *testing.T, worker *coretest.Core) {
	t.Helper()
	if status, _ := worker.WaitExit(t).Sys().(syscall.WaitStatus); status.Signal() != syscall.SIGKILL {
		t.Fatalf("ended with %v, want the fault to kill it", status)
	}
}

// Os três laços e a porta dos avisos no core worker de verdade, com uma queda em cada ponto de parada.
func TestWorkerProcess(t *testing.T) {
	w := start(t)
	testkit.NATS(t)
	ana := w.person(t)
	worker := coretest.Process(t, w.pg, "worker", "FAULT=worker.charge_created:kill")
	output := strings.Builder{}
	restart := func(env ...string) {
		output.WriteString(worker.Output())
		worker.Restart(t, env...)
	}

	id := w.request(t, ana, 1500)
	killed(t, worker)
	created, exists := w.provider.Charge(id)
	if !exists {
		t.Fatal("it fell before the charge was created")
	}
	w.want(t, id, "requested", 0, 0)
	restart("FAULT=")
	worker.Ready(t)
	w.until(t, id, "awaiting_payment")
	if got := w.text(t, "SELECT provider_charge_id FROM deposits WHERE id = $1", id); got != created.Id {
		t.Errorf("charge %s, want the first one, %s", got, created.Id)
	}

	w.provider.Settle(t, id, "paid")
	webhook := w.provider.Webhook(t, id)
	w.addr = worker.Addr
	for i, point := range []string{"worker.webhook_claimed", "worker.before_commit"} {
		restart("FAULT=" + point + ":kill")
		if i == 0 {
			worker.Ready(t)
			_, _ = w.provider.Send(t, w.addr, webhook) // guardado antes da resposta; a queda pode vir antes dela
		}
		killed(t, worker)
		if got := w.text(t, "SELECT status || attempts FROM webhook_inbox WHERE webhook_id = $1", webhook.ID); got != "pending"+string(rune('1'+i)) {
			t.Errorf("%s: webhook %s, want the attempt already counted", point, got)
		}
		w.want(t, id, "awaiting_payment", 0, 0)
	}
	restart("FAULT=")
	worker.Ready(t)
	w.until(t, id, "credited")
	w.treated(t, webhook, "processed")
	w.want(t, id, "credited", 1, 1500)

	// Sem aviso nenhum, quem credita é a consulta, e uma queda no meio dela também não deixa metade.
	restart("PROVIDER_POLL_FAST=50ms", "FAULT=worker.before_commit:kill")
	worker.Ready(t)
	silent := w.request(t, ana, 700)
	w.until(t, silent, "awaiting_payment")
	w.provider.Settle(t, silent, "paid")
	killed(t, worker)
	w.want(t, silent, "awaiting_payment", 0, 1500)
	restart("FAULT=")
	w.until(t, silent, "credited")
	w.want(t, silent, "credited", 1, 2200)

	output.WriteString(worker.Output())
	if strings.Contains(output.String(), "/pay/") {
		t.Error("the log has a payment address")
	}
}
