package testkit_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"flowbank/pkg/messages"
	"flowbank/pkg/platform/bus"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/testkit"
)

func event(seq int64) messages.Event {
	return messages.Event{ID: uuid.New(), Seq: seq, Type: "core.user.registered.v1", OccurredAt: time.Now(), Data: json.RawMessage(`{}`)}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not in 10s", what)
		}
	}
}

// inbox guarda o seq do que chega, na ordem.
type inbox struct {
	mu   sync.Mutex
	seqs []int64
	raws []string
}

func (i *inbox) Handle(_ context.Context, e messages.Event) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.seqs, i.raws = append(i.seqs, e.Seq), append(i.raws, string(e.Raw))
	return nil
}

func (i *inbox) Dead(context.Context, string, []byte, string) error {
	return errors.New("unexpected dead message")
}

func (i *inbox) got() []int64 {
	i.mu.Lock()
	defer i.mu.Unlock()
	return slices.Clone(i.seqs)
}

func (i *inbox) want(t *testing.T, seqs ...int64) {
	t.Helper()
	eventually(t, "events", func() bool { return len(i.got()) >= len(seqs) })
	if got := i.got(); !slices.Equal(got, seqs) {
		t.Errorf("got %v, want %v", got, seqs)
	}
}

// read liga um leitor de verdade, como o do serviço, a NATS_URL.
func read(t *testing.T, service, reader string, h bus.Handler) {
	t.Helper()
	nc, js, err := bus.Connect(t.Context(), service)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	var running sync.WaitGroup
	running.Go(func() { _ = bus.Read(ctx, js, "CORE", reader, h) })
	t.Cleanup(func() { cancel(); running.Wait(); nc.Close() })
}

func TestNATSHasTheRealReaders(t *testing.T) {
	t.Setenv("RETRY_BASE", "70ms")
	b := testkit.NATS(t)
	for reader, atOnce := range map[string]int{"audit": 1, "risk": 64, "notifications": 64, "core": 64} {
		c := b.Reader(t, reader).Config
		if c.MaxAckPending != atOnce || len(c.BackOff) != 7 || c.BackOff[0] != 70*time.Millisecond {
			t.Errorf("%s: MaxAckPending %d, BackOff %v", reader, c.MaxAckPending, c.BackOff)
		}
	}
	// Cada serviço devolve pelo seu próprio usuário do broker.
	for _, subject := range []string{"risk.alert.raised.v1", "audit.checkpoint.signed.v1"} {
		e := event(0)
		e.Type = subject
		b.Publish(t, e)
	}
	if n := b.Reader(t, "core").NumPending; n != 2 {
		t.Errorf("core has %d events waiting, want 2", n)
	}
}

func TestSecretsOfAllServersTogether(t *testing.T) {
	pg := testkit.Postgres(t, "audit")
	testkit.NATS(t)
	for range 2 { // o banco não pode tirar as chaves nem a autoridade do broker
		pg.Pool(t, db.Config{Role: "audit_app"})
	}
	nc, _, err := bus.Connect(t.Context(), "audit")
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	eventually(t, "connection to NATS", nc.IsConnected)
}

func TestOnlySecrets(t *testing.T) {
	all := testkit.AddSecrets(t, map[string][]byte{"ca.crt": []byte("a"), "db_core_api": []byte("b"), "db_core_owner": []byte("c")})
	dir := testkit.OnlySecrets(t, "ca.crt", "db_core_api")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Name() != "ca.crt" || entries[1].Name() != "db_core_api" {
		t.Errorf("got %v", entries)
	}
	if content, err := os.ReadFile(filepath.Join(dir, "db_core_api")); err != nil || string(content) != "b" {
		t.Errorf("db_core_api has %q, %v", content, err)
	}
	if os.Getenv("SECRETS_DIR") != all { // o teste continua com todos
		t.Error("SECRETS_DIR changed")
	}
}

func TestPublishAgainPassesTheFilter(t *testing.T) {
	b := testkit.NATS(t)
	var risk inbox
	read(t, "risk", "risk", &risk)
	e := event(1)
	b.Publish(t, e)
	b.Publish(t, e)
	risk.want(t, 1, 1)
	if risk.raws[0] != risk.raws[1] {
		t.Errorf("got two different events:\n%s\n%s", risk.raws[0], risk.raws[1])
	}
	received := messages.Event{Type: e.Type, Raw: []byte(risk.raws[0] + " ")} // o texto exato, e não outro equivalente
	b.Publish(t, received)
	risk.want(t, 1, 1, 1)
	if risk.raws[2] != string(received.Raw) {
		t.Errorf("published %q, received %q", received.Raw, risk.raws[2])
	}
}

func TestAuditReceivesTheChosenOrder(t *testing.T) {
	b := testkit.NATS(t)
	var audit inbox
	b.Publish(t, event(3))
	b.Publish(t, event(1))
	b.Publish(t, event(2))
	read(t, "audit", "audit", &audit)
	audit.want(t, 3, 1, 2)
}

func TestHoldingTheFirstChangesTheOrder(t *testing.T) {
	t.Setenv("RETRY_BASE", "30s") // com os 2 s normais, uma máquina lenta receberia o primeiro duas vezes
	b := testkit.NATS(t)
	var risk inbox
	direct := "tls://" + b.Addr()
	proxy := testkit.Proxy(t, b.Addr())
	t.Setenv("NATS_URL", "tls://"+proxy.Addr())
	read(t, "risk", "risk", &risk)
	eventually(t, "first copy waiting", func() bool { return b.Reader(t, "risk").NumWaiting == 1 })
	proxy.Hold()
	b.Publish(t, event(1))
	eventually(t, "first event delivered", func() bool { return b.Reader(t, "risk").NumAckPending == 1 })

	t.Setenv("NATS_URL", direct)
	read(t, "risk", "risk", &risk)
	b.Publish(t, event(2))
	b.Publish(t, event(3))
	risk.want(t, 2, 3)
	proxy.Release()
	risk.want(t, 2, 3, 1)
	eventually(t, "all confirmed", func() bool { i := b.Reader(t, "risk"); return i.NumAckPending == 0 && i.NumPending == 0 })
}

func TestNATSStopsAndLosesItsVolume(t *testing.T) {
	b := testkit.NATS(t)
	b.Publish(t, event(1))
	b.Stop(t)
	b.Resume(t)
	if n := b.Reader(t, "audit").NumPending; n != 1 {
		t.Errorf("%d events after a restart, want 1", n)
	}
	b.Wipe(t)
	b.Setup(t)
	if n := b.Reader(t, "audit").NumPending; n != 0 {
		t.Errorf("%d events after losing the volume, want 0", n)
	}
	var audit inbox
	read(t, "audit", "audit", &audit)
	b.Publish(t, event(1)) // republish: mesmas chaves, mesmo endereço
	audit.want(t, 1)
}
