package messaging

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
	"reflect"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"flowbank/pkg/messages"
)

func schema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	file, err := os.Open("../../../api/events.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	document, err := jsonschema.UnmarshalJSON(file)
	if err != nil {
		t.Fatal(err)
	}
	compiler := jsonschema.NewCompiler()
	compiler.AssertFormat()
	if err := compiler.AddResource("events.json", document); err != nil {
		t.Fatal(err)
	}
	compiled, err := compiler.Compile("events.json")
	if err != nil {
		t.Fatal(err)
	}
	return compiled
}

// create grava n eventos por conns conexões ao mesmo tempo, como o core_api faria.
func (e environment) create(t *testing.T, n, conns int) {
	t.Helper()
	var wg sync.WaitGroup
	for range conns {
		c := e.pg.Connect(t, "core_api")
		wg.Go(func() {
			defer func() { _ = c.Close(context.Background()) }() // o papel tem limite de conexões
			for range n / conns {
				trace := fmt.Sprintf("%x", [16]byte(uuid.New()))
				if _, err := c.Exec(t.Context(), `SELECT record_security_event('login_failed', NULL, NULL, '{}', $1)`, trace); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	wg.Wait()
}

const (
	total       = `SELECT count(*) FROM outbox_events`
	unpublished = `SELECT count(*) FROM outbox_events WHERE published_at IS NULL`
	published   = `SELECT count(*) FROM outbox_events WHERE published_at IS NOT NULL`
	leaders     = `SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND granted`
)

// wantAllInOrder espera tudo sair e confere o banco e o fluxo inteiro: seq de 1 em diante, sem lacuna, e uma só
// mensagem por evento, na ordem de seq, igual ao que está no banco e válida no esquema.
func (e environment) wantAllInOrder(t *testing.T) {
	t.Helper()
	eventually(t, 40*time.Second, "everything published", func() bool { return e.count(t, unpublished) == 0 })
	want := e.count(t, total)
	if got := e.count(t, `SELECT count(DISTINCT seq) FROM outbox_events WHERE seq BETWEEN 1 AND $1`, want); got != want {
		t.Errorf("%d of %d events have a seq between 1 and %d", got, want, want)
	}
	if err := ResetReader(t.Context(), dial(t, "nats-setup").js, "risk"); err != nil {
		t.Fatal(err)
	}
	risk := dial(t, "risk")
	if got := info(t, risk, "CORE", "risk").NumPending; got != uint64(want) { //nolint:gosec // contagem pequena
		t.Errorf("%d messages for %d events", got, want)
	}
	consumer, err := risk.js.Consumer(t.Context(), "CORE", "risk")
	if err != nil {
		t.Fatal(err)
	}
	valid := schema(t)
	for seq := 1; seq <= want; {
		batch, err := consumer.Fetch(min(60, want-seq+1), jetstream.FetchMaxWait(5*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		before := seq
		for m := range batch.Messages() {
			var got messages.Event
			if err := json.Unmarshal(m.Data(), &got); err != nil {
				t.Fatal(err)
			}
			instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(m.Data()))
			if err != nil {
				t.Fatal(err)
			}
			if err := valid.Validate(instance); err != nil {
				t.Errorf("%s: %v\n%s", m.Subject(), err, m.Data())
			}
			var same bool
			err = e.owner.QueryRow(t.Context(), `SELECT type = $2 AND type = $3 AND occurred_at = $4 AND coalesce(trace_id, '') = $5 AND data = $6
				FROM outbox_events WHERE id = $1 AND seq = $7`, got.ID, got.Type, m.Subject(), got.OccurredAt, got.TraceID, got.Data, seq).Scan(&same)
			if err != nil || !same || got.Seq != int64(seq) || m.Headers().Get("Nats-Msg-Id") != got.ID.String() {
				t.Fatalf("message %d is not the event with that seq: %v, %v, %s", seq, same, err, m.Data())
			}
			if err := m.Ack(); err != nil {
				t.Fatal(err)
			}
			seq++
		}
		if seq == before {
			t.Fatalf("the stream ended at %d of %d: %v", seq-1, want, batch.Error())
		}
	}
}

// replica publica dentro deste processo, com conexões próprias.
func (e environment) replica(t *testing.T) (stop func()) {
	t.Helper()
	return background(t, (&Publisher{Pool: e.pool(t), JS: dial(t, "core-worker").js}).Run)
}

const program = `package main

import (
	"context"
	"os"

	"flowbank/core/internal/messaging"
	"flowbank/pkg/platform/bus"
	"flowbank/pkg/platform/db"
)

func main() {
	ctx := context.Background()
	pool, err := db.Open(ctx, db.Config{Host: os.Args[1], Database: "flowbank", Role: "core_worker", MaxConns: 8})
	if err != nil {
		panic(err)
	}
	_, js, err := bus.Connect(ctx, "core-worker")
	if err != nil {
		panic(err)
	}
	panic((&messaging.Publisher{Pool: pool, JS: js}).Run(ctx))
}
`

func build(t *testing.T) (binary string) {
	t.Helper()
	dir, err := os.MkdirTemp(".", "_program") // dentro do módulo, porque o pacote é dele; com _, não entra em ./...
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(program), 0o600); err != nil {
		t.Fatal(err)
	}
	binary = filepath.Join(t.TempDir(), "program")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-tags", "faultinject", "-o", binary, "./"+dir).CombinedOutput(); err != nil { //nolint:gosec // argumentos do próprio teste
		t.Fatalf("%v\n%s", err, out)
	}
	return binary
}

// process publica em outro processo. ended recebe o fim dele.
func (e environment) process(t *testing.T, binary, fault string) (p *os.Process, ended <-chan error) {
	t.Helper()
	cmd := exec.Command(binary, e.pg.Addr()) //nolint:gosec,noctx // argumentos do próprio teste; quem o encerra é o Cleanup
	cmd.Env = append(os.Environ(), "FAULT="+fault)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done, reaped := make(chan error, 1), make(chan struct{})
	go func() { done <- cmd.Wait(); close(reaped) }()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-reaped
		if t.Failed() {
			t.Logf("process with FAULT=%q: %s", fault, out.String())
		}
	})
	return cmd.Process, done
}

// tracer só se liga ao primeiro provider do processo; com um por execução, -count=2 não veria spans.
var (
	spans       = tracetest.NewInMemoryExporter()
	recordSpans = sync.OnceFunc(func() { otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSyncer(spans))) })
)

func TestPublisher(t *testing.T) {
	recordSpans()
	spans.Reset()
	e := startAll(t)
	binary := build(t)

	t.Run("every type of event", func(t *testing.T) {
		if _, err := e.owner.Exec(t.Context(), everyEvent); err != nil {
			t.Fatal(err)
		}
		if got := e.count(t, `SELECT count(DISTINCT type) FROM outbox_events`); got != 7 {
			t.Fatalf("the scenario has %d types, want the 7 of the core", got)
		}
		stop := e.replica(t)
		e.wantAllInOrder(t)
		stop()
		eventually(t, 5*time.Second, "the lock released", func() bool { return e.count(t, leaders) == 0 })
		var id, traceID string
		if err := e.owner.QueryRow(t.Context(), `SELECT id, trace_id FROM outbox_events WHERE type = 'core.transaction.recorded.v1' LIMIT 1`).Scan(&id, &traceID); err != nil {
			t.Fatal(err)
		}
		found := false
		for _, s := range spans.GetSpans() {
			for _, a := range s.Attributes {
				found = found || a.Value.AsString() == id && s.SpanContext.TraceID().String() == traceID
			}
		}
		if !found {
			t.Error("no span in the trace of the event")
		}
	})

	t.Run("two publishers", func(t *testing.T) {
		defer e.replica(t)()
		defer e.replica(t)()
		spans.Reset()
		e.create(t, 500, 10)
		e.wantAllInOrder(t)
		// O broker descarta as cópias por 2 minutos e esconderia dois publicando ao mesmo tempo.
		sent := 0
		for _, s := range spans.GetSpans() {
			if s.SpanKind == trace.SpanKindProducer {
				sent++
			}
		}
		if sent != 500 {
			t.Errorf("500 events sent %d times, want once each", sent)
		}
	})

	t.Run("an event that fails holds the next ones", func(t *testing.T) {
		e.create(t, 20, 1)
		var victim string
		if err := e.owner.QueryRow(t.Context(), `SELECT id FROM outbox_events WHERE published_at IS NULL ORDER BY id OFFSET 9 LIMIT 1`).Scan(&victim); err != nil {
			t.Fatal(err)
		}
		broken, ended := e.process(t, binary, "worker.numbered:error:"+victim)
		eventually(t, 10*time.Second, "the events before it", func() bool { return e.count(t, unpublished) <= 11 })
		e.create(t, 1, 1) // só ganha seq na volta seguinte, quando a que falhou já terminou
		eventually(t, 10*time.Second, "another turn", func() bool { return e.count(t, `SELECT count(*) FROM outbox_events WHERE seq IS NULL`) == 0 })
		if got := e.count(t, unpublished); got != 12 {
			t.Errorf("%d events waiting, want the broken one and the 11 after it", got)
		}
		if err := broken.Kill(); err != nil {
			t.Fatal(err)
		}
		<-ended //nolint:errcheck // só espera o fim
		defer e.replica(t)()
		e.wantAllInOrder(t)
	})

	t.Run("connection of the leader killed", func(t *testing.T) {
		defer e.replica(t)()
		defer e.replica(t)()
		creating := make(chan struct{})
		super := e.pg.Connect(t, "postgres")
		before := e.count(t, published)
		go func() { defer close(creating); e.create(t, 500, 10) }()
		for i := range 5 {
			eventually(t, 20*time.Second, "publishing", func() bool { return e.count(t, published) >= before+(i+1)*60 })
			killed := 0
			eventually(t, 5*time.Second, "a leader to kill", func() bool {
				err := super.QueryRow(t.Context(), `SELECT count(pg_terminate_backend(pid)) FROM pg_locks WHERE locktype = 'advisory' AND granted`).Scan(&killed)
				return err == nil && killed == 1
			})
			if left := e.count(t, unpublished); left == 0 && i == 0 {
				t.Error("nothing was left to publish when the connection was killed")
			}
		}
		<-creating
		e.wantAllInOrder(t)
	})

	for _, point := range []string{"worker.numbered", "worker.published"} {
		t.Run("process killed at "+point, func(t *testing.T) {
			e.create(t, 100, 10)
			var victim string
			if err := e.owner.QueryRow(t.Context(), `SELECT id FROM outbox_events WHERE published_at IS NULL ORDER BY id OFFSET 49 LIMIT 1`).Scan(&victim); err != nil {
				t.Fatal(err)
			}
			_, ended := e.process(t, binary, point+":kill:"+victim)
			select {
			case err := <-ended:
				var exit *exec.ExitError
				if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL { //nolint:errcheck // o tipo é fixo no Unix
					t.Fatalf("ended with %v", err)
				}
			case <-time.After(20 * time.Second):
				t.Fatal("did not fall")
			}
			if got := e.count(t, unpublished); got != 51 {
				t.Fatalf("%d events not marked when it fell at the 50th of 100, want 51", got)
			}
			defer e.replica(t)()
			e.wantAllInOrder(t)
		})
	}
}

// Um processo congelado não fecha a conexão: sem um prazo no banco, seguraria a trava para sempre.
func TestPublisherFrozen(t *testing.T) {
	e := startAll(t)
	frozen, _ := e.process(t, build(t), "")
	e.create(t, 10, 1)
	eventually(t, 10*time.Second, "first events", func() bool { return e.count(t, published) == 10 })
	if err := frozen.Signal(syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	defer e.replica(t)()
	e.create(t, 100, 10)
	e.wantAllInOrder(t)
	if err := frozen.Signal(syscall.SIGCONT); err != nil {
		t.Fatal(err)
	}
	e.create(t, 100, 10)
	e.wantAllInOrder(t)
}

// A conexão do líder com o NATS fica muda, sem fechar: outra réplica assume em segundos.
func TestPublisherMuted(t *testing.T) {
	e := startAll(t)
	c := dial(t, "core-worker")
	defer background(t, (&Publisher{Pool: e.pool(t), JS: c.js}).Run)()
	e.create(t, 10, 1)
	eventually(t, 10*time.Second, "first events", func() bool { return e.count(t, published) == 10 })
	defer e.replica(t)()
	e.broker.Mute(t, c.LocalAddr())
	e.create(t, 100, 10)
	eventually(t, 15*time.Second, "another replica publishing", func() bool { return e.count(t, unpublished) == 0 })
	e.wantAllInOrder(t)
}

type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

// lines conta as linhas que têm todos os textos.
func (l *logBuffer) lines(texts ...string) (n int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for line := range strings.Lines(l.b.String()) {
		if !slices.ContainsFunc(texts, func(s string) bool { return !strings.Contains(line, s) }) {
			n++
		}
	}
	return n
}

func captureLog(t *testing.T) *logBuffer {
	t.Helper()
	log, previous := &logBuffer{}, slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(log, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return log
}

func TestPublisherStuckIsLogged(t *testing.T) {
	log := captureLog(t)
	e := startAll(t)

	thief := e.pg.Connect(t, "core_worker") // outra réplica, presa: nenhum outro papel alcança a trava
	var taken bool
	if err := thief.QueryRow(t.Context(), `SELECT pg_try_advisory_lock(1, 0)`).Scan(&taken); err != nil || !taken {
		t.Fatalf("lock taken = %v, %v", taken, err)
	}
	e.create(t, 1, 1)
	defer e.replica(t)()
	const warning = "a trava está com outro"
	super := e.pg.Connect(t, "postgres")
	eventually(t, 10*time.Second, "the replica looked for late events", func() bool {
		var n int
		err := super.QueryRow(t.Context(), `SELECT count(*) FROM pg_stat_activity WHERE usename = 'core_worker' AND query LIKE '%occurred_at <%'`).Scan(&n)
		return err == nil && n > 0
	})
	if log.lines(warning) != 0 {
		t.Error("warned about an event of a moment ago")
	}
	if _, err := e.owner.Exec(t.Context(), `INSERT INTO outbox_events (type, data, occurred_at) VALUES ('core.security.recorded.v1', '{}', now() - interval '61 seconds')`); err != nil {
		t.Fatal(err)
	}
	eventually(t, 10*time.Second, "warning", func() bool { return log.lines("level=WARN", warning) > 0 })
	if err := thief.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	eventually(t, 10*time.Second, "published after the lock was free", func() bool { return e.count(t, unpublished) == 0 })
	if got := log.lines(warning); got != 1 {
		t.Errorf("%d warnings in less than a minute, want 1", got)
	}

	// O nats.go recusa o que passa de max_payload. Pular criaria uma lacuna: a fila para e o log diz por quê.
	// O banco não a deixa entrar: só o dono consegue tirar a regra.
	var id string
	if _, err := e.owner.Exec(t.Context(), `ALTER TABLE outbox_events DROP CONSTRAINT outbox_events_data_check`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.owner.Exec(t.Context(), `SELECT record_security_event('login_failed', NULL, NULL, jsonb_build_object('x', repeat('x', 1100000)), NULL)`); err != nil {
		t.Fatal(err)
	}
	if err := e.owner.QueryRow(t.Context(), `SELECT id FROM outbox_events WHERE published_at IS NULL`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	eventually(t, 10*time.Second, "refusal", func() bool {
		return log.lines("level=WARN", id, "core.security.recorded.v1", " 1100", "maximum payload") == 1
	})
}

// O que o banco aceita, o broker tem de aceitar: um evento que não sai para a fila de todos.
func TestEverythingStoredCanLeave(t *testing.T) {
	e := startAll(t)
	risk := dial(t, "risk")
	defer e.replica(t)()

	var rule string
	if err := e.owner.QueryRow(t.Context(), `SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conname = 'outbox_events_data_check'`).Scan(&rule); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rule, "<= 16384)") || risk.MaxPayload() != 1<<20 {
		t.Errorf("the database has %s and the broker takes %d bytes: when one changes, check that 6 times the first still fits in the second, and change both here",
			rule, risk.MaxPayload())
	}

	// O mesmo número em bigint, 1<<32, e a trava antiga do publicador: o que core_api alcança é outra família.
	holder, err := e.pg.Connect(t, "core_api").Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := holder.Exec(t.Context(), `SELECT pg_advisory_xact_lock(k) FROM unnest(ARRAY[0, 1, 4294967296, hashtextextended('outbox publisher', 2)]) k`); err != nil {
		t.Fatal(err)
	}
	if got := e.count(t, `SELECT count(*) FROM pg_locks l JOIN pg_stat_activity a USING (pid) WHERE l.locktype = 'advisory' AND a.usename = 'core_api'`); got != 4 {
		t.Fatalf("core_api holds %d locks, want 4", got)
	}

	const record = `SELECT record_security_event('login_failed', NULL, NULL, $1::jsonb, NULL)`
	api := e.pg.Connect(t, "core_api")
	details := func(text string) string { return `{"x": ` + text + `}` }
	if _, err := api.Exec(t.Context(), record, details("0")); err != nil {
		t.Fatal(err)
	}
	room := 16384 - e.count(t, `SELECT octet_length(data::text) - 1 FROM outbox_events`)
	consumer, err := risk.js.Consumer(t.Context(), "CORE", "risk")
	if err != nil {
		t.Fatal(err)
	}
	receive := func(what string) (m jetstream.Msg, got messages.Event) {
		m, err := consumer.Next(jetstream.FetchMaxWait(10 * time.Second))
		if err != nil {
			t.Fatalf("%s did not leave: %v", what, err)
		}
		if err := errors.Join(json.Unmarshal(m.Data(), &got), m.Ack()); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		return m, got
	}
	receive("the first event")
	lists := func(inside int) string {
		return strings.Repeat("[", room/2) + strings.Repeat("1", inside) + strings.Repeat("]", room/2)
	}
	for what, text := range map[string]struct{ largest, above string }{
		"text that grows six times": {`"` + strings.Repeat("<", room-2) + `"`, `"` + strings.Repeat("<", room-1) + `"`},
		"nested lists":              {lists(room % 2), lists(room%2 + 1)},
	} {
		var refused *pgconn.PgError
		if _, err := api.Exec(t.Context(), record, details(text.above)); !errors.As(err, &refused) || refused.Code != "23514" {
			t.Errorf("%s: got %v one byte above the limit, want a refusal", what, err)
		}
		if _, err := api.Exec(t.Context(), record, details(text.largest)); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		m, event := receive(what)
		var got, want struct{ Details any }
		if err := errors.Join(json.Unmarshal(event.Data, &got), json.Unmarshal([]byte(`{"details": `+details(text.largest)+`}`), &want)); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s arrived changed", what)
		}
		t.Logf("%s: %d bytes in the broker", what, len(m.Data()))
	}
}

// Com a fila parada, cada motivo volta ao log uma vez por minuto, mesmo que dois se alternem.
func TestReportOncePerMinute(t *testing.T) {
	log := captureLog(t)
	synctest.Test(t, func(t *testing.T) {
		p := &Publisher{}
		for second := range 150 {
			p.report(t.Context(), nil)
			p.report(t.Context(), fmt.Errorf("reason %d", second%2))
			time.Sleep(time.Second)
		}
	})
	for _, reason := range []string{"reason 0", "reason 1"} {
		if got := log.lines(reason); got != 3 {
			t.Errorf("%s: %d lines in 150 s, want 3", reason, got)
		}
	}
}

func TestPublisherWithoutBroker(t *testing.T) {
	e := startAll(t)
	defer e.replica(t)()
	e.create(t, 20, 2)
	eventually(t, 10*time.Second, "events before", func() bool { return e.count(t, published) == 20 })

	e.broker.Stop(t)
	recordSpans()
	spans.Reset()
	stopped := time.Now()
	_, ended := e.process(t, build(t), "") // o core-worker que sobe antes do NATS
	for down := time.Now(); time.Since(down) < 10*time.Second; {
		e.create(t, 10, 2)
		eventually(t, 5*time.Second, "numbered without a broker", func() bool { return e.count(t, `SELECT count(*) FROM outbox_events WHERE seq IS NULL`) == 0 })
	}
	if got := e.count(t, unpublished); got == 0 || got != e.count(t, total)-20 {
		t.Errorf("%d events waiting, want all but the first 20", got)
	}
	if got := e.count(t, leaders); got > 1 {
		t.Errorf("%d leaders, want at most 1", got)
	}
	attempts := 0
	for _, s := range spans.GetSpans() {
		if s.Name == "publish outbox" {
			attempts++
		}
	}
	if limit := int(time.Since(stopped).Seconds()) + 2; attempts == 0 || attempts > limit {
		t.Errorf("%d attempts without a broker, want from 1 to %d: one per second", attempts, limit)
	}
	select {
	case err := <-ended:
		t.Errorf("the process that started without a broker ended: %v", err)
	default:
	}
	e.broker.Resume(t)
	e.wantAllInOrder(t)
	select {
	case err := <-ended:
		t.Errorf("the process ended: %v", err)
	default:
	}
}

// everyEvent passa por cada gatilho e por cada formato de details, com os textos livres que não podem sair.
const everyEvent = `DO $$
DECLARE
  trace constant text := '4bf92f3577b34da6a3ce929d0e0e4736';
  hash  constant bytea := sha256('x');
  bank  constant uuid := '00000000-0000-0000-0000-000000000001';
  ana uuid; bia uuid; carla uuid; davi uuid; wa uuid; wb uuid; dep uuid; tx uuid; req uuid; act uuid; alert uuid := uuidv7();
BEGIN
  INSERT INTO users (email, display_name, password_hash) VALUES ('ana@example.com', 'Ana', 'x') RETURNING id INTO ana;
  INSERT INTO users (email, display_name, password_hash) VALUES ('bia@example.com', 'Bia', 'x') RETURNING id INTO bia;
  INSERT INTO users (email, display_name, password_hash, role) VALUES ('carla@example.com', 'Carla', 'x', 'admin') RETURNING id INTO carla;
  INSERT INTO users (email, display_name, password_hash, role) VALUES ('davi@example.com', 'Davi', 'x', 'admin') RETURNING id INTO davi;
  INSERT INTO accounts (user_id, name) VALUES (ana, 'A') RETURNING id INTO wa;
  INSERT INTO accounts (user_id, name) VALUES (bia, 'B') RETURNING id INTO wb;

  INSERT INTO deposits (user_id, wallet_id, amount_cents, idempotency_key, request_hash, trace_id) VALUES (ana, wa, 500000, uuidv7(), hash, trace) RETURNING id INTO dep;
  UPDATE deposits SET status = 'awaiting_payment', provider_charge_id = 'ch_01', payment_url = 'http://provider/secret' WHERE id = dep;
  UPDATE deposits SET status = 'credited' WHERE id = dep;
  INSERT INTO transactions (type, status, source_account_id, destination_account_id, amount_cents, deposit_id, initiated_by, idempotency_key, request_hash, trace_id)
    VALUES ('deposit', 'completed', bank, wa, 500000, dep, ana, dep, hash, trace) RETURNING id INTO tx;
  INSERT INTO ledger_entries (transaction_id, account_id, amount_cents) VALUES (tx, bank, -500000), (tx, wa, 500000);
  INSERT INTO deposits (user_id, wallet_id, amount_cents, idempotency_key, request_hash, trace_id) VALUES (ana, wa, 100, uuidv7(), hash, trace) RETURNING id INTO dep;
  UPDATE deposits SET status = 'under_review', provider_amount_cents = 90 WHERE id = dep;
  INSERT INTO admin_actions (kind, target_deposit_id, reason, requested_by, trace_id) VALUES ('close_deposit', dep, 'valor diferente', carla, trace);

  INSERT INTO transactions (type, status, rejection_code, source_account_id, destination_account_id, amount_cents, description, initiated_by, idempotency_key, request_hash, trace_id)
    VALUES ('transfer', 'rejected', 'insufficient_funds', wb, wa, 1, 'texto livre', bia, uuidv7(), hash, trace);
  FOR i IN 1..2 LOOP
    INSERT INTO transactions (type, status, source_account_id, destination_account_id, amount_cents, description, initiated_by, idempotency_key, request_hash, trace_id)
      VALUES ('transfer', 'completed', wa, wb, 1500, 'texto livre', ana, uuidv7(), hash, trace) RETURNING id INTO tx;
    INSERT INTO ledger_entries (transaction_id, account_id, amount_cents) VALUES (tx, wa, -1500), (tx, wb, 1500);
    INSERT INTO reversal_requests (transaction_id, requested_by, reason, idempotency_key, request_hash, trace_id)
      VALUES (tx, ana, 'texto livre', uuidv7(), hash, trace) RETURNING id INTO req;
    IF i = 1 THEN
      UPDATE reversal_requests SET status = 'denied', denied_by = carla, denial_reason = 'não procede', decided_at = clock_timestamp() WHERE id = req;
    END IF;
  END LOOP;
  INSERT INTO reversal_approvals (request_id, admin_id) VALUES (req, carla);
  UPDATE reversal_requests SET status = 'approved', decided_at = clock_timestamp() WHERE id = req;
  INSERT INTO transactions (type, status, source_account_id, destination_account_id, amount_cents, reverses_transaction_id, initiated_by, idempotency_key, request_hash, trace_id)
    VALUES ('reversal', 'completed', wb, wa, 1500, tx, ana, req, hash, trace) RETURNING id INTO tx;
  INSERT INTO ledger_entries (transaction_id, account_id, amount_cents) VALUES (tx, wb, -1500), (tx, wa, 1500);

  INSERT INTO admin_actions (kind, target_wallet_id, reason, requested_by, trace_id) VALUES ('freeze_wallet', wb, 'suspeita', carla, trace);
  INSERT INTO admin_actions (kind, target_wallet_id, reason, requested_by, trace_id) VALUES ('unfreeze_wallet', wb, 'resolvido', carla, trace) RETURNING id INTO act;
  UPDATE admin_actions SET status = 'applied', decided_by = davi, decided_at = clock_timestamp() WHERE id = act;
  INSERT INTO admin_actions (kind, target_user_id, new_limit_cents, reason, requested_by, trace_id) VALUES ('raise_limit', bia, 900000, 'pedido', carla, trace) RETURNING id INTO act;
  UPDATE admin_actions SET status = 'denied', decided_by = davi, decided_at = clock_timestamp() WHERE id = act;
  INSERT INTO admin_actions (kind, target_user_id, new_limit_cents, reason, requested_by, trace_id) VALUES ('raise_limit', bia, 900000, 'pedido', davi, trace);
  PERFORM lower_own_limit(bia, 1000, trace);

  INSERT INTO risk_alerts (id, rule, subject_user_id, transaction_ids, detected_at) VALUES (alert, 'pass_through', ana, ARRAY[tx], clock_timestamp());
  UPDATE risk_alerts SET status = 'dismissed', resolved_by = carla, resolution = 'uso normal', resolved_at = clock_timestamp() WHERE id = alert;

  PERFORM record_security_event('login_failed', NULL, NULL, '{}', trace);
  PERFORM record_security_event('customer_viewed', carla, ana, '{"view": "search"}', trace);
  PERFORM record_security_event('second_factor_replaced', ana, ana, '{"method": "app_code"}', trace);
  PERFORM record_security_event('wallet_created', ana, ana, jsonb_build_object('wallet_id', wa), trace);
  PERFORM remove_admin(davi);
END $$`
