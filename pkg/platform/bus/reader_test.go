package bus

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/nats-io/nats.go/jetstream"

	"flowbank/internal/natstest"
	"flowbank/pkg/messages"
	"flowbank/pkg/platform/telemetry"
)

const (
	base    = 50 * time.Millisecond
	traceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	private = "ana@example.com"
)

type call struct {
	id, lastErr, trace string
	raw                []byte
	at                 time.Time
}

// recorder guarda as chamadas. handle e dead, por id, decidem a resposta; sem eles, tudo dá certo.
type recorder struct {
	mu            sync.Mutex
	handled, dead []call
	handle        map[string]func(n int) error
	bury          func(n int) error
}

func (r *recorder) Handle(ctx context.Context, e messages.Event) error {
	r.mu.Lock()
	r.handled = append(r.handled, call{id: e.ID.String(), trace: telemetry.TraceID(ctx), raw: e.Raw, at: time.Now()})
	n, answer := count(r.handled, e.ID.String()), r.handle[e.ID.String()]
	r.mu.Unlock()
	if answer == nil {
		return nil
	}
	return answer(n)
}

func (r *recorder) Dead(ctx context.Context, eventID string, raw []byte, lastErr string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.dead = append(r.dead, call{id: eventID, lastErr: lastErr, trace: telemetry.TraceID(ctx), raw: raw, at: time.Now()})
	if r.bury == nil {
		return nil
	}
	return r.bury(len(r.dead))
}

func count(calls []call, id string) (n int) {
	for _, c := range calls {
		if c.id == id {
			n++
		}
	}
	return n
}

func (r *recorder) calls(id string) (handled, dead []call) {
	r.mu.Lock()
	defer r.mu.Unlock()
	other := func(c call) bool { return c.id != id }
	return slices.DeleteFunc(slices.Clone(r.handled), other), slices.DeleteFunc(slices.Clone(r.dead), other)
}

type safeBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}
func (b *safeBuffer) String() string { b.mu.Lock(); defer b.mu.Unlock(); return b.b.String() }

func connect(t *testing.T, service string) jetstream.JetStream {
	t.Helper()
	nc, js, err := Connect(t.Context(), service)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	return js
}

// send publica um evento novo e devolve o id e o texto dele.
func send(t *testing.T, js jetstream.JetStream, subject string) (id string, raw []byte) {
	t.Helper()
	e := messages.Event{ID: uuid.New(), Type: subject, OccurredAt: time.Now(), TraceID: traceID, Data: json.RawMessage(`{}`)}
	raw, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	sendRaw(t, js, subject, raw)
	return e.ID.String(), raw
}

func sendRaw(t *testing.T, js jetstream.JetStream, subject string, raw []byte) (position uint64) {
	t.Helper()
	ack, err := js.Publish(t.Context(), subject, raw, jetstream.WithMsgID(uuid.NewString()))
	if err != nil {
		t.Fatal(err)
	}
	return ack.Sequence
}

// read lê até o fim do teste e confere que só então termina.
func read(t *testing.T, js jetstream.JetStream, stream, reader string, h Handler) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context())) // o de t termina antes do Cleanup
	done := make(chan error, 1)
	go func() { done <- Read(ctx, js, stream, reader, h) }()
	t.Cleanup(func() {
		select {
		case err := <-done:
			t.Errorf("Read ended by itself: %v", err)
			return
		default:
		}
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("Read returned %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("Read did not stop with its context")
		}
	})
}

func settled(t *testing.T, js jetstream.JetStream, stream, reader string) {
	t.Helper()
	eventually(t, 10*time.Second, reader+" acknowledged everything", func() bool {
		c, err := js.Consumer(t.Context(), stream, reader)
		return err == nil && c.CachedInfo().NumAckPending == 0 && c.CachedInfo().NumPending == 0
	})
}

func TestRead(t *testing.T) {
	log := &safeBuffer{}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(log, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	t.Setenv("RETRY_BASE", base.String())
	server := natstest.Start(t, "../../../deploy/nats/nats.conf")
	server.Secrets(t, t.TempDir())
	setup, worker, audit, risk := connect(t, "nats-setup"), connect(t, "core-worker"), connect(t, "audit"), connect(t, "risk")

	// Os mesmos leitores de core/internal/messaging, que este pacote não pode importar.
	delays, err := RetryDelays()
	if err != nil {
		t.Fatal(err)
	}
	reader := func(t *testing.T, stream, name string, atOnce int) {
		t.Helper()
		if _, err := setup.CreateConsumer(t.Context(), stream, jetstream.ConsumerConfig{Durable: name, AckPolicy: jetstream.AckExplicitPolicy,
			MaxAckPending: atOnce, BackOff: delays, MaxDeliver: -1}); err != nil {
			t.Fatal(err)
		}
	}
	for stream, subjects := range map[string][]string{"CORE": {"core.>"}, "FEEDBACK": {"risk.>", "audit.>"}} {
		if _, err := setup.CreateStream(t.Context(), jetstream.StreamConfig{Name: stream, Subjects: subjects}); err != nil {
			t.Fatal(err)
		}
	}
	reader(t, "CORE", "audit", 1)
	reader(t, "CORE", "risk", 64)
	reader(t, "CORE", "notifications", 64)
	reader(t, "FEEDBACK", "core", 64)

	// Cada parte usa um leitor só seu; os eventos das outras passam por ele sem efeito.
	t.Run("parts", func(t *testing.T) {
		t.Run("waits, then dead", func(t *testing.T) { t.Parallel(); testWaits(t, worker, risk) })
		t.Run("order", func(t *testing.T) { t.Parallel(); testOrder(t, worker, audit) })
		t.Run("process killed", func(t *testing.T) { t.Parallel(); testKilled(t, worker) })
		t.Run("feedback", func(t *testing.T) { t.Parallel(); testFeedback(t, worker, risk) })
	})

	t.Run("deadlines", func(t *testing.T) {
		t.Run("handling that does not end", func(t *testing.T) { t.Parallel(); testDeadline(t, worker, log) })
		t.Run("connection that went silent", func(t *testing.T) { t.Parallel(); testMuted(t, server, worker) })
	})

	t.Run("broker or reader gone for a while", func(t *testing.T) {
		r := &recorder{}
		read(t, risk, "CORE", "risk", r)
		handled := func(id string) func() bool {
			return func() bool { h, _ := r.calls(id); return len(h) == 1 }
		}
		first, _ := send(t, worker, "core.x")
		eventually(t, 5*time.Second, "event before", handled(first))
		server.Stop(t)
		eventually(t, 10*time.Second, "disconnected", func() bool { return !risk.Conn().IsConnected() })
		server.Resume(t)
		eventually(t, 20*time.Second, "connected", worker.Conn().IsConnected)
		second, _ := send(t, worker, "core.x")
		eventually(t, 20*time.Second, "event after the broker came back", handled(second))

		eventually(t, 20*time.Second, "nats-setup connected", setup.Conn().IsConnected) // cada conexão volta no seu tempo
		if err := setup.DeleteConsumer(t.Context(), "CORE", "risk"); err != nil {
			t.Fatal(err)
		}
		reader(t, "CORE", "risk", 64)
		eventually(t, 20*time.Second, "everything again from the new reader", func() bool { h, _ := r.calls(first); return len(h) == 2 })
	})

	if strings.Contains(log.String(), private) {
		t.Error("the log has the value of a parameter")
	}
}

func testWaits(t *testing.T, worker, risk jetstream.JetStream) {
	repeated, raw := send(t, worker, "core.x")
	sendRaw(t, worker, "core.x", raw)
	bad, badRaw := send(t, worker, "core.x")
	good, _ := send(t, worker, "core.x")
	r := &recorder{
		handle: map[string]func(int) error{bad: func(n int) error { return fmt.Errorf("failure %d", n) }},
		bury: func(n int) error { // a décima entrega também só pode ir para Dead
			if n == 1 {
				return errors.New("no database")
			}
			return nil
		},
	}
	read(t, risk, "CORE", "risk", r)

	eventually(t, 30*time.Second, "dead", func() bool { _, dead := r.calls(bad); return len(dead) > 1 })
	settled(t, risk, "CORE", "risk")
	if handled, dead := r.calls(repeated); len(handled) != 2 || len(dead) != 0 {
		t.Errorf("the repeated event was handled %d times and buried %d; want 2 and 0", len(handled), len(dead))
	}
	handled, dead := r.calls(bad)
	if len(handled) != 8 || len(dead) != 2 {
		t.Fatalf("handled %d times and buried %d; want 8 and 2, the first without success", len(handled), len(dead))
	}
	for i := 1; i < 8; i++ {
		want := base << (i - 1)
		if got := handled[i].at.Sub(handled[i-1].at); got < want*9/10 || got > 2*want+500*time.Millisecond {
			t.Errorf("wait after failure %d: %v, want %v", i, got, want)
		}
	}
	if wait := dead[0].at.Sub(handled[7].at); wait > time.Second {
		t.Errorf("buried %v after the eighth failure, want at once", wait)
	}
	for _, d := range dead {
		if d.lastErr != "failure 8" || !bytes.Equal(d.raw, badRaw) {
			t.Errorf("buried with %q and %s", d.lastErr, d.raw)
		}
	}
	if !bytes.Equal(handled[0].raw, badRaw) {
		t.Errorf("Raw = %s, want the received text", handled[0].raw)
	}
	if handled[0].trace != traceID || dead[0].trace != traceID {
		t.Errorf("trace of Handle %s and of Dead %s, want the one of the event", handled[0].trace, dead[0].trace)
	}
	if others, _ := r.calls(good); len(others) != 1 || others[0].at.After(handled[2].at) {
		t.Errorf("the next event waited for the bad one: %+v", others)
	}
}

// blocker conta as entregas e deixa cada evento decidir com o ctx na mão.
type blocker struct {
	mu     sync.Mutex
	times  map[string]int
	handle map[string]func(ctx context.Context, n int) error
	dead   func(ctx context.Context)
}

func (b *blocker) Handle(ctx context.Context, e messages.Event) error {
	id := e.ID.String()
	b.mu.Lock()
	b.times[id]++
	n, answer := b.times[id], b.handle[id]
	b.mu.Unlock()
	if answer == nil {
		return nil
	}
	return answer(ctx, n)
}

func (b *blocker) Dead(ctx context.Context, _ string, _ []byte, _ string) error {
	b.dead(ctx)
	return nil
}

func (b *blocker) handled(id string) int { b.mu.Lock(); defer b.mu.Unlock(); return b.times[id] }

func testDeadline(t *testing.T, worker jetstream.JetStream, log *safeBuffer) {
	const limit = 8 * time.Second
	stuck, _ := send(t, worker, "core.x")
	slow, _ := send(t, worker, "core.x")
	sendRaw(t, worker, "core.x", []byte("unreadable"))
	release, buried := make(chan struct{}), make(chan time.Duration, 1)
	b := &blocker{times: map[string]int{}, handle: map[string]func(context.Context, int) error{
		stuck: func(_ context.Context, n int) error { // nem olha o ctx
			if n == 1 {
				<-release
			}
			return nil
		},
		slow: func(ctx context.Context, n int) error {
			if n > 1 {
				return nil
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-release:
				return errors.New("the ctx did not end")
			}
		},
	}, dead: func(ctx context.Context) {
		end, _ := ctx.Deadline()
		select {
		case buried <- time.Until(end):
		default:
		}
	}}
	begin := time.Now()
	read(t, worker, "CORE", "notifications", b)
	read(t, worker, "CORE", "notifications", b) // a outra réplica
	t.Cleanup(func() { close(release) })        // antes do fim dos dois, que esperam o tratamento

	eventually(t, 5*time.Second, "both held", func() bool { return b.handled(stuck) == 1 && b.handled(slow) == 1 })
	eventually(t, 2*limit, "both again", func() bool { return b.handled(stuck) == 2 && b.handled(slow) == 2 })
	if got := time.Since(begin); got < limit {
		t.Errorf("came back after %v, before the deadline", got)
	}
	if left := <-buried; left <= 0 || left > limit {
		t.Errorf("Dead has %v, want up to %v", left, limit)
	}
	if !strings.Contains(log.String(), stuck) {
		t.Error("nothing in the log about the handling that does not end")
	}
}

func testMuted(t *testing.T, server *natstest.Server, worker jetstream.JetStream) {
	audit := connect(t, "audit")
	r := &recorder{}
	read(t, audit, "CORE", "audit", r)
	handled := func(id string) func() bool { return func() bool { h, _ := r.calls(id); return len(h) > 0 } }
	before, _ := send(t, worker, "core.x")
	eventually(t, 10*time.Second, "event before", handled(before))
	server.Mute(t, audit.Conn().LocalAddr())
	after, _ := send(t, worker, "core.x")
	eventually(t, 50*time.Second, "event after the connection went silent", handled(after))
}

func TestSafeText(t *testing.T) {
	if got := safeText(errors.New("bad \xff and \x00, ç")); got != "bad \uFFFD and \uFFFD, ç" {
		t.Errorf("%q does not fit in a text column", got)
	}
}

// Com duas réplicas, um evento que falhou aqui pode ser concluído na outra, e a entrada dele nunca seria apagada.
func TestLastErrsAreBounded(t *testing.T) {
	r := &reading{lastErrs: map[uint64]string{}}
	for position := range uint64(10_000) {
		r.remember(position, "failure")
	}
	if n := len(r.lastErrs); n < 64 || n > 200 || r.lastErrs[9_999] == "" || r.lastErrs[9_999-63] == "" {
		t.Errorf("%d kept; want the last 64 deliveries at least, and few more", n)
	}
}

func testOrder(t *testing.T, worker, audit jetstream.JetStream) {
	var ids []string
	for range 5 {
		id, _ := send(t, worker, "core.x")
		ids = append(ids, id)
	}
	fail := func(times int) func(int) error {
		return func(n int) error {
			if n <= times {
				return errors.New("not yet")
			}
			return nil
		}
	}
	r := &recorder{handle: map[string]func(int) error{ids[0]: fail(3), ids[2]: fail(2)}}
	read(t, audit, "CORE", "audit", r)
	eventually(t, 20*time.Second, "last event", func() bool { h, _ := r.calls(ids[4]); return len(h) == 1 })
	r.mu.Lock()
	defer r.mu.Unlock()
	var got []string
	for _, c := range r.handled {
		if slices.Contains(ids, c.id) {
			got = append(got, c.id)
		}
	}
	if want := []string{ids[0], ids[0], ids[0], ids[0], ids[1], ids[2], ids[2], ids[2], ids[3], ids[4]}; !slices.Equal(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}

func testFeedback(t *testing.T, worker, risk jetstream.JetStream) {
	const subject = "risk.alert.raised.v1"
	event := func(id, kind, data string) string {
		return fmt.Sprintf(`{"id":%q,"seq":null,"type":%q,"occurred_at":"2026-12-24T18:00:00Z","trace_id":null,"data":%s}`, id, kind, data)
	}
	unreadable := map[string]string{
		"empty":          "",
		"text":           "hello " + private,
		"invalid bytes":  "\xff\x00",
		"cut":            `{"id":"019b5170-0a00-7000-8000-00000000000a",`,
		"no id":          event("00000000-0000-0000-0000-000000000000", subject, "{}"),
		"broken id":      event(private, subject, "{}"),
		"broken time":    strings.Replace(event(uuid.NewString(), subject, "{}"), "2026-12-24T18:00:00Z", private, 1),
		"data not there": strings.Replace(event(uuid.NewString(), subject, "{}"), `"data"`, `"other"`, 1),
		"data is null":   event(uuid.NewString(), subject, "null"),
		// A permissão é por assunto: sem comparar os dois, o risk mandaria uma prova em nome do audit.
		"type of another service": event(uuid.NewString(), "audit.checkpoint.signed.v1", "{}"),
	}
	positions := map[string]uint64{}
	for name, raw := range unreadable {
		positions[name] = sendRaw(t, risk, subject, []byte(raw))
	}
	slow, _ := send(t, risk, subject)
	leaks := map[string]error{}
	for _, err := range []error{
		fmt.Errorf("insert: %w", &pgconn.PgError{Severity: "ERROR", Code: "22P02", Message: "invalid input syntax for type uuid: " + private}),
		errors.New("banco indisponível: prazo esgotado: ERROR: value too long: " + private + " (SQLSTATE 22001)"),
		errors.New("failed to encode args[0]: unable to encode " + private),
		errors.New("unable to encode \"" + private + "\" into binary format for uuid"), // no COPY e no protocolo simples
	} {
		id, _ := send(t, risk, subject)
		leaks[id] = err
	}
	r := &recorder{
		handle: map[string]func(int) error{slow: func(int) error { <-time.After(12 * base); return nil }},
		bury: func(n int) error {
			if n <= 3 {
				return errors.New("no database")
			}
			return nil
		},
	}
	for id, err := range leaks {
		r.handle[id] = func(int) error { return err }
	}
	read(t, worker, "FEEDBACK", "core", r)
	read(t, worker, "FEEDBACK", "core", r) // como a outra réplica: receberia o que voltasse no meio do tratamento

	for name, raw := range unreadable {
		id := fmt.Sprintf("stream:%d", positions[name])
		eventually(t, 20*time.Second, name+" buried", func() bool { _, dead := r.calls(id); return len(dead) > 0 })
		if _, dead := r.calls(id); string(dead[0].raw) != raw || dead[0].lastErr == "" || strings.Contains(dead[0].lastErr, private) {
			t.Errorf("%s: buried with %q and %q", name, dead[0].raw, dead[0].lastErr)
		}
	}
	for id := range leaks {
		eventually(t, 30*time.Second, "failure buried", func() bool { _, dead := r.calls(id); return len(dead) > 0 })
		if _, dead := r.calls(id); dead[0].lastErr == "" || strings.Contains(dead[0].lastErr, private) {
			t.Errorf("last error: %q", dead[0].lastErr)
		}
	}
	settled(t, worker, "FEEDBACK", "core")
	r.mu.Lock()
	defer r.mu.Unlock()
	if got := count(r.handled, slow); got != 1 {
		t.Errorf("the slow event was handled %d times; its delivery expired during the handling", got)
	}
	if len(r.dead) != len(unreadable)+len(leaks)+3 {
		t.Errorf("Dead was called %d times, want one per message and the 3 that failed", len(r.dead))
	}
	if len(r.handled) != 1+8*len(leaks) {
		t.Errorf("Handle was called %d times; an unreadable event reached it", len(r.handled))
	}
}

const program = `package main

import (
	"context"
	"fmt"

	"flowbank/pkg/messages"
	"flowbank/pkg/platform/bus"
)

type handler struct{}

func (handler) Handle(_ context.Context, e messages.Event) error { fmt.Println("handled", e.ID); return nil }
func (handler) Dead(_ context.Context, id string, _ []byte, lastErr string) error {
	fmt.Println("dead", id, lastErr)
	return nil
}

func main() {
	_, js, err := bus.Connect(context.Background(), "core-worker")
	if err != nil {
		panic(err)
	}
	panic(bus.Read(context.Background(), js, "CORE", "notifications", handler{}))
}
`

func testKilled(t *testing.T, worker jetstream.JetStream) {
	dir, err := os.MkdirTemp(".", "_program")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(program), 0o600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "program")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-tags", "faultinject", "-o", binary, "./"+dir).CombinedOutput(); err != nil { //nolint:gosec // argumentos do próprio teste
		t.Fatalf("%v\n%s", err, out)
	}
	// run espera o processo cair ou escrever until; então o encerra. Devolve o que ele escreveu.
	run := func(fault, until string) (output string, killed bool) {
		out := &safeBuffer{}
		cmd := exec.CommandContext(t.Context(), binary)
		cmd.Env, cmd.Stdout = append(os.Environ(), "FAULT="+fault), out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		for limit := time.After(30 * time.Second); ; {
			select {
			case err := <-done:
				var exit *exec.ExitError
				if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL { //nolint:errcheck // o tipo é fixo no Unix
					t.Fatalf("ended with %v: %s", err, out)
				}
				return out.String(), true
			case <-limit:
				_ = cmd.Process.Kill()
				<-done //nolint:errcheck // só espera o fim
				t.Fatalf("neither fell nor wrote %q in 30 s: %s", until, out)
			case <-time.After(5 * time.Millisecond):
				if strings.Contains(out.String(), until) {
					_ = cmd.Process.Kill()
					<-done //nolint:errcheck // só espera o fim
					return out.String(), false
				}
			}
		}
	}

	poison, _ := send(t, worker, "core.x")
	good, _ := send(t, worker, "core.x")
	falls, all := 0, ""
	for {
		out, killed := run("consumer.received:kill:"+poison, "dead "+poison)
		all += out
		if !killed {
			break
		}
		if falls++; falls > 8 {
			t.Fatal("still killing the process after 8 falls")
		}
	}
	if falls != 8 || strings.Contains(all, "handled "+poison) || !strings.Contains(all, "handled "+good) {
		t.Errorf("%d falls, want 8, with the other event handled: %s", falls, all)
	}

	// Efeito gravado e confirmação perdida: o evento volta.
	lost, _ := send(t, worker, "core.x")
	if out, killed := run("consumer.before_ack:kill:"+lost, "never"); !killed || !strings.Contains(out, "handled "+lost) {
		t.Errorf("killed = %v: %s", killed, out)
	}
	if out, _ := run("", "handled "+lost); !strings.Contains(out, "handled "+lost) {
		t.Errorf("did not come back: %s", out)
	}
}
