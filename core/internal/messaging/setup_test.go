package messaging

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"flowbank/internal/natstest"
	"flowbank/pkg/platform/bus"
)

const natsConf = "../../../deploy/nats/nats.conf"

// client é a conexão de um serviço. refused recebe o que o broker nega sem responder a quem pediu.
type client struct {
	*nats.Conn
	js      jetstream.JetStream
	refused chan error
}

func dial(t *testing.T, service string) client {
	t.Helper()
	nc, js, err := bus.Connect(t.Context(), service)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	c := client{nc, js, make(chan error, 100)}
	nc.SetErrorHandler(func(_ *nats.Conn, _ *nats.Subscription, err error) { c.refused <- err })
	return c
}

// ask manda um pedido e devolve a resposta, ou o motivo de não haver uma.
func (c client) ask(t *testing.T, subject string, body []byte) ([]byte, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	type answer struct {
		m   *nats.Msg
		err error
	}
	answers := make(chan answer, 1)
	go func() {
		m, err := c.RequestWithContext(ctx, subject, body)
		answers <- answer{m, err}
	}()
	select {
	case a := <-answers:
		if a.err != nil {
			return nil, a.err
		}
		return a.m.Data, nil
	case err := <-c.refused:
		cancel()
		<-answers
		return nil, err
	}
}

func wantRefused(t *testing.T, what string, answer []byte, err error) {
	t.Helper()
	if !errors.Is(err, nats.ErrPermissionViolation) && !errors.Is(err, nats.ErrNoResponders) {
		t.Errorf("%s: got %s, %v; want a refusal", what, answer, err)
	}
}

func info(t *testing.T, c client, stream, reader string) *jetstream.ConsumerInfo {
	t.Helper()
	consumer, err := c.js.Consumer(t.Context(), stream, reader)
	if err != nil {
		t.Fatalf("%s of %s: %v", reader, stream, err)
	}
	return consumer.CachedInfo()
}

// next recebe o próximo evento do leitor e o confirma.
func next(t *testing.T, c client, stream, reader string) string {
	t.Helper()
	consumer, err := c.js.Consumer(t.Context(), stream, reader)
	if err != nil {
		t.Fatal(err)
	}
	m, err := consumer.Next(jetstream.FetchMaxWait(5 * time.Second))
	if err != nil {
		t.Fatalf("%s: %v", reader, err)
	}
	if err := m.DoubleAck(t.Context()); err != nil {
		t.Fatal(err)
	}
	return string(m.Data())
}

func publish(t *testing.T, c client, subject, body string) {
	t.Helper()
	if _, err := c.js.Publish(t.Context(), subject, []byte(body)); err != nil {
		t.Fatalf("%s: %v", subject, err)
	}
}

func TestSetup(t *testing.T) {
	natstest.Start(t, natsConf).Secrets(t, t.TempDir())
	setup, worker, audit, risk := dial(t, "nats-setup"), dial(t, "core-worker"), dial(t, "audit"), dial(t, "risk")
	if err := Setup(t.Context(), setup.js); err != nil {
		t.Fatal(err)
	}
	// size é quantas mensagens o fluxo já recebeu, vista por um leitor.
	size := func(t *testing.T, stream string) uint64 {
		t.Helper()
		reader := map[string]string{"CORE": "notifications", "FEEDBACK": "core"}[stream]
		i := info(t, worker, stream, reader)
		return i.Delivered.Stream + i.NumPending
	}

	t.Run("readers as in the table", func(t *testing.T) {
		for _, tc := range []struct {
			c              client
			stream, reader string
			atOnce         int
		}{{audit, "CORE", "audit", 1}, {risk, "CORE", "risk", 64}, {worker, "CORE", "notifications", 64}, {worker, "FEEDBACK", "core", 64}} {
			got := info(t, tc.c, tc.stream, tc.reader).Config
			if got.MaxAckPending != tc.atOnce || got.AckPolicy != jetstream.AckExplicitPolicy || got.DeliverPolicy != jetstream.DeliverAllPolicy ||
				got.MaxDeliver != -1 || got.InactiveThreshold != 0 ||
				!slices.Equal(got.BackOff, []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 32 * time.Second, 64 * time.Second, 128 * time.Second}) {
				t.Errorf("%s: %+v", tc.reader, got)
			}
		}
	})

	t.Run("streams kept on disk forever", func(t *testing.T) {
		if len(streams) != 2 {
			t.Fatalf("%d streams", len(streams))
		}
		for _, config := range streams {
			stream, err := setup.js.CreateStream(t.Context(), config) // igual ao que existe: só devolve o que o servidor guardou
			if err != nil {
				t.Fatal(err)
			}
			got := stream.CachedInfo().Config
			want := map[string][]string{"CORE": {"core.>"}, "FEEDBACK": {"risk.>", "audit.>"}}[got.Name]
			if !slices.Equal(got.Subjects, want) || got.Storage != jetstream.FileStorage || got.Retention != jetstream.LimitsPolicy ||
				got.MaxAge != 0 || got.MaxMsgs != -1 || got.MaxBytes != -1 || got.MaxMsgsPerSubject != -1 ||
				!got.DenyDelete || !got.DenyPurge || got.AllowRollup || got.AllowMsgTTL || got.Duplicates != 2*time.Minute {
				t.Errorf("%+v", got)
			}
		}
	})

	t.Run("each service publishes only its subject", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			c       client
			allowed []string
		}{
			{"core-worker", worker, []string{"core.transaction.recorded.v1", "core.security.recorded.v1"}},
			{"audit", audit, []string{"audit.checkpoint.signed.v1"}},
			{"risk", risk, []string{"risk.alert.raised.v1"}},
			{"nats-setup", setup, nil},
		} {
			before := size(t, "CORE") + size(t, "FEEDBACK")
			for _, subject := range []string{"core.transaction.recorded.v1", "core.security.recorded.v1", "core.x", "audit.checkpoint.signed.v1", "audit.x",
				"risk.alert.raised.v1", "risk.alert.raised.v2", "risk.x", "other", "$JS.API.STREAM.CREATE.CORE", "$SYS.REQ.SERVER.PING"} {
				answer, err := tc.c.ask(t, subject, []byte("{}"))
				if !slices.Contains(tc.allowed, subject) && (tc.name != "core-worker" || subject != "core.x") {
					wantRefused(t, tc.name+" to "+subject, answer, err)
					continue
				}
				var ack struct{ Stream string }
				if err != nil || json.Unmarshal(answer, &ack) != nil || ack.Stream == "" {
					t.Errorf("%s to %s: %s, %v; want it stored", tc.name, subject, answer, err)
				}
			}
			want := uint64(len(tc.allowed))
			if tc.name == "core-worker" { // core.x também é core.>
				want++
			}
			if got := size(t, "CORE") + size(t, "FEEDBACK") - before; got != want {
				t.Errorf("%s stored %d messages, want %d", tc.name, got, want)
			}
		}
	})

	t.Run("the broker does not publish for a service", func(t *testing.T) {
		// O servidor não confere o assunto de resposta. Sem uma conta por serviço, a confirmação de um alerta ou um
		// evento lido entraria em um fluxo pela mão do próprio broker.
		core, feedback := size(t, "CORE"), size(t, "FEEDBACK")
		for _, tc := range []struct {
			c                client
			subject, replyTo string
		}{
			{risk, "risk.alert.raised.v1", "core.transaction.recorded.v1"},
			{risk, "BUS.API.CONSUMER.INFO.CORE.risk", "core.transaction.recorded.v1"},
			{risk, "BUS.API.CONSUMER.MSG.NEXT.CORE.risk", "core.transaction.recorded.v1"},
			{risk, "BUS.API.CONSUMER.MSG.NEXT.CORE.risk", "audit.checkpoint.signed.v1"},
			{audit, "audit.checkpoint.signed.v1", "core.transaction.recorded.v1"},
			{audit, "BUS.API.CONSUMER.MSG.NEXT.CORE.audit", "risk.alert.raised.v1"},
			{worker, "core.x", "audit.checkpoint.signed.v1"},
			{setup, "BUS.API.CONSUMER.DELETE.CORE.absent", "core.transaction.recorded.v1"},
		} {
			if err := errors.Join(tc.c.PublishRequest(tc.subject, tc.replyTo, []byte("1")), tc.c.Flush()); err != nil {
				t.Fatal(err)
			}
		}
		// Uma mensagem legítima de cada lado fecha a fila: o que tivesse entrado já estaria contado.
		publish(t, worker, "core.x", "last")
		publish(t, audit, "audit.checkpoint.signed.v1", "last")
		if got := size(t, "CORE") - core; got != 2 {
			t.Errorf("CORE received %d messages, want the 2 of core-worker", got)
		}
		if got := size(t, "FEEDBACK") - feedback; got != 3 {
			t.Errorf("FEEDBACK received %d messages, want 3", got)
		}
	})

	t.Run("nobody else's reader", func(t *testing.T) {
		readers := map[string]string{"audit": "CORE", "risk": "CORE", "notifications": "CORE", "core": "FEEDBACK"}
		for _, tc := range []struct {
			name string
			c    client
			own  []string
		}{{"core-worker", worker, []string{"notifications", "core"}}, {"audit", audit, []string{"audit"}}, {"risk", risk, []string{"risk"}}, {"nats-setup", setup, nil}} {
			for reader, stream := range readers {
				if slices.Contains(tc.own, reader) {
					info(t, tc.c, stream, reader)
					continue
				}
				for _, prefix := range []string{"BUS.API", "$JS.API"} {
					for _, call := range []string{"CONSUMER.MSG.NEXT.", "CONSUMER.INFO."} {
						subject := prefix + "." + call + stream + "." + reader
						answer, err := tc.c.ask(t, subject, []byte("1"))
						wantRefused(t, tc.name+" to "+subject, answer, err)
					}
				}
				subject := "$JS.ACK." + stream + "." + reader + ".1.1.1.1.0"
				answer, err := tc.c.ask(t, subject, []byte("+ACK"))
				wantRefused(t, tc.name+" to "+subject, answer, err)
			}
			for _, subject := range []string{">", "core.>", "risk.>", "audit.>", "$JS.>", "_R_.>", "$SYS.>"} { // nem escutando ao lado
				if _, err := tc.c.SubscribeSync(subject); err != nil {
					t.Fatal(err)
				}
				if err := tc.c.Flush(); err != nil {
					t.Fatal(err)
				}
				select {
				case err := <-tc.c.refused:
					wantRefused(t, "subscribe", nil, err)
				case <-time.After(5 * time.Second):
					t.Errorf("%s listens to %s", tc.name, subject)
				}
			}
		}
	})

	t.Run("only nats-setup touches readers, and nobody removes messages", func(t *testing.T) {
		core, feedback := size(t, "CORE"), size(t, "FEEDBACK")
		forbidden := []string{"STREAM.CREATE.OTHER", "STREAM.UPDATE.CORE", "STREAM.UPDATE.FEEDBACK", "STREAM.DELETE.CORE", "STREAM.DELETE.FEEDBACK",
			"STREAM.PURGE.CORE", "STREAM.PURGE.FEEDBACK", "STREAM.MSG.DELETE.CORE", "STREAM.MSG.DELETE.FEEDBACK", "STREAM.MSG.GET.CORE", "DIRECT.GET.CORE",
			"STREAM.SNAPSHOT.CORE", "STREAM.RESTORE.CORE", "STREAM.LIST", "STREAM.NAMES", "INFO"}
		structure := []string{"STREAM.CREATE.CORE", "STREAM.CREATE.FEEDBACK", "CONSUMER.CREATE.CORE.other", "CONSUMER.CREATE.CORE.risk", "CONSUMER.DURABLE.CREATE.CORE.other",
			"CONSUMER.DELETE.CORE.audit", "CONSUMER.DELETE.CORE.risk", "CONSUMER.DELETE.CORE.notifications", "CONSUMER.DELETE.FEEDBACK.core",
			"CONSUMER.PAUSE.CORE.risk", "CONSUMER.RESET.CORE.risk", "CONSUMER.UNPIN.CORE.risk", "CONSUMER.LEADER.STEPDOWN.CORE.risk"}
		for name, c := range map[string]client{"core-worker": worker, "audit": audit, "risk": risk, "nats-setup": setup} {
			calls := forbidden
			if name != "nats-setup" {
				calls = append(slices.Clone(forbidden), structure...)
			}
			for _, call := range calls {
				for _, prefix := range []string{"BUS.API.", "$JS.API."} {
					answer, err := c.ask(t, prefix+call, []byte(`{"seq":1}`))
					wantRefused(t, name+" to "+prefix+call, answer, err)
				}
			}
		}
		if size(t, "CORE") != core || size(t, "FEEDBACK") != feedback {
			t.Error("the streams changed")
		}
		info(t, audit, "CORE", "audit")
		info(t, risk, "CORE", "risk")
	})

	t.Run("no header deletes a message", func(t *testing.T) {
		before := size(t, "CORE")
		for header, value := range map[string]string{"Nats-Rollup": "all", "Nats-TTL": "1s"} {
			_, err := worker.js.PublishMsg(t.Context(), &nats.Msg{Subject: "core.x", Header: nats.Header{header: {value}}, Data: []byte("{}")})
			if err == nil {
				t.Errorf("%s was accepted", header)
			}
		}
		if got := size(t, "CORE"); got != before {
			t.Errorf("%d messages, want %d", got, before)
		}
	})

	t.Run("again, nothing changes", func(t *testing.T) {
		first := next(t, audit, "CORE", "audit")
		created := info(t, audit, "CORE", "audit")
		if err := Setup(t.Context(), setup.js); err != nil {
			t.Fatal(err)
		}
		again := info(t, audit, "CORE", "audit")
		if !again.Created.Equal(created.Created) || again.AckFloor.Stream != 1 || first == "" {
			t.Errorf("the reader of audit went from %+v to %+v", created, again)
		}
	})

	t.Run("another RETRY_BASE keeps the position", func(t *testing.T) {
		t.Setenv("RETRY_BASE", "100ms")
		if err := Setup(t.Context(), setup.js); err != nil {
			t.Fatal(err)
		}
		if got := info(t, audit, "CORE", "audit"); got.Config.BackOff[0] != 100*time.Millisecond || got.AckFloor.Stream != 1 {
			t.Errorf("%+v", got)
		}
		t.Setenv("RETRY_BASE", "nonsense")
		if err := Setup(t.Context(), setup.js); err == nil {
			t.Error("accepted RETRY_BASE=nonsense")
		}
	})

	t.Run("reset one reader", func(t *testing.T) {
		publish(t, worker, "core.x", "one more")
		first := next(t, risk, "CORE", "risk")
		second := next(t, risk, "CORE", "risk")
		floor := info(t, audit, "CORE", "audit").AckFloor.Stream
		if err := ResetReader(t.Context(), setup.js, "risk"); err != nil {
			t.Fatal(err)
		}
		if a, b := next(t, risk, "CORE", "risk"), next(t, risk, "CORE", "risk"); a != first || b != second {
			t.Errorf("after the reset: %q, %q; want %q, %q", a, b, first, second)
		}
		if got := info(t, audit, "CORE", "audit").AckFloor.Stream; got != floor {
			t.Errorf("the reader of audit moved from %d to %d", floor, got)
		}
		// Uma queda entre apagar e recriar deixa o leitor ausente: repetir tem de bastar.
		if err := setup.js.DeleteConsumer(t.Context(), "CORE", "risk"); err != nil {
			t.Fatal(err)
		}
		if err := ResetReader(t.Context(), setup.js, "risk"); err != nil {
			t.Error(err)
		}
		info(t, risk, "CORE", "risk")
		if err := ResetReader(t.Context(), setup.js, "nobody"); err == nil {
			t.Error("reset a reader that does not exist")
		}
	})
}

// Um pedido de leitura tem várias respostas: avisos de que o broker está vivo e um evento de cada vez. Todas têm de
// atravessar as contas, e não só a primeira: o evento perdido só voltaria depois da espera.
func TestReadersGetEveryAnswer(t *testing.T) {
	natstest.Start(t, natsConf).Secrets(t, t.TempDir())
	setup, worker, audit, risk := dial(t, "nats-setup"), dial(t, "core-worker"), dial(t, "audit"), dial(t, "risk")
	if err := Setup(t.Context(), setup.js); err != nil {
		t.Fatal(err)
	}
	answers := map[string]*nats.Subscription{}
	for reader, c := range map[string]client{"CORE.audit": audit, "CORE.risk": risk, "CORE.notifications": worker, "FEEDBACK.core": worker} {
		inbox := c.NewInbox()
		sub, err := c.SubscribeSync(inbox)
		if err != nil {
			t.Fatal(err)
		}
		answers[reader] = sub
		if err := c.PublishRequest("BUS.API.CONSUMER.MSG.NEXT."+reader, inbox, []byte(`{"batch":3,"expires":20000000000,"idle_heartbeat":500000000}`)); err != nil {
			t.Fatal(err)
		}
	}
	for reader, sub := range answers {
		for n := range 2 {
			if m, err := sub.NextMsg(5 * time.Second); err != nil || m.Header.Get("Status") != "100" {
				t.Errorf("%s: heartbeat %d: %+v, %v", reader, n+1, m, err)
			}
		}
	}
	for _, body := range []string{"1", "2", "3"} {
		publish(t, worker, "core.x", body)
		publish(t, risk, "risk.alert.raised.v1", body)
	}
	for reader, sub := range answers {
		for _, want := range []string{"1", "2", "3"} {
			m, err := sub.NextMsg(5 * time.Second)
			for err == nil && m.Header.Get("Status") == "100" {
				m, err = sub.NextMsg(5 * time.Second)
			}
			if err != nil {
				t.Errorf("%s: event %s: %v", reader, want, err)
				break
			}
			if string(m.Data) != want {
				t.Errorf("%s: got %q %v, want event %s", reader, m.Data, m.Header, want)
			}
			if err := m.Ack(); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestSetupWithoutBroker(t *testing.T) {
	server := natstest.Start(t, natsConf)
	server.Secrets(t, t.TempDir())
	server.Stop(t)
	setup := dial(t, "nats-setup")
	done := make(chan error, 1)
	go func() { done <- Setup(t.Context(), setup.js) }()
	server.Resume(t)
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("the broker came up and Setup gave up: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Error("Setup did not finish")
	}
}
