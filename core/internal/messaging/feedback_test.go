package messaging

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/nats-io/nats.go/jetstream"

	"flowbank/pkg/messages"
)

const (
	alertType      = "risk.alert.raised.v1"
	checkpointType = "audit.checkpoint.signed.v1"
	dead           = `SELECT count(*) FROM dead_messages WHERE event_id = $1 AND consumer = 'core' AND payload = $2 AND last_error LIKE $3`
)

func raise(t *testing.T, c client, subject string, e messages.Event) (id uuid.UUID, raw string) {
	t.Helper()
	if e.ID == uuid.Nil {
		e.ID = uuid.New()
	}
	e.OccurredAt = time.Now()
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	raiseRaw(t, c, subject, string(b))
	return e.ID, string(b)
}

func raiseRaw(t *testing.T, c client, subject, raw string) {
	t.Helper()
	if _, err := c.js.Publish(t.Context(), subject, []byte(raw), jetstream.WithMsgID(uuid.NewString())); err != nil {
		t.Fatal(err)
	}
}

// settled espera o leitor confirmar tudo o que há no fluxo. Só então nada volta mais, nem para o leitor seguinte.
func settled(t *testing.T, c client) {
	t.Helper()
	eventually(t, 10*time.Second, "everything acknowledged", func() bool {
		reader, err := c.js.Consumer(t.Context(), "FEEDBACK", feedbackReader)
		return err == nil && reader.CachedInfo().NumPending == 0 && reader.CachedInfo().NumAckPending == 0
	})
}

// A mesma mensagem pode chegar mais de uma vez, como diz bus.Handler, e aqui isso é fácil: com RETRY_BASE de 10 ms, basta
// a máquina atrasar a confirmação por mais que isso. Por isso o teste confere quais mensagens foram tratadas e o que
// ficou gravado, com tudo confirmado, e não quantas vezes cada função rodou.
func TestFeedback(t *testing.T) {
	t.Setenv("RETRY_BASE", "10ms")
	e := startAll(t)
	pool := e.pool(t)
	worker, audit, risk := dial(t, "core-worker"), dial(t, "audit"), dial(t, "risk")
	data := json.RawMessage(`{"note":"ç"}`)

	t.Run("nobody treats it yet", func(t *testing.T) {
		defer background(t, func(ctx context.Context) error { return (&Feedback{Pool: pool}).Run(ctx, worker.js) })()
		alert, alertRaw := raise(t, risk, alertType, messages.Event{Type: alertType, Data: data})
		checkpoint, checkpointRaw := raise(t, audit, checkpointType, messages.Event{Type: checkpointType, Data: data})
		eventually(t, 10*time.Second, "both kept", func() bool {
			return e.count(t, dead, alert, alertRaw, "%"+alertType+"%") == 1 && e.count(t, dead, checkpoint, checkpointRaw, "%"+checkpointType+"%") == 1
		})
		settled(t, worker) // sem isto, uma delas poderia voltar na parte seguinte, que tem quem a trate
	})

	t.Run("each to its function, in a transaction", func(t *testing.T) {
		var person uuid.UUID
		if err := e.owner.QueryRow(t.Context(), `INSERT INTO users (email, display_name, password_hash) VALUES ('ana@example.com', 'Ana', 'x') RETURNING id`).Scan(&person); err != nil {
			t.Fatal(err)
		}
		var alerts atomic.Int32
		var checkpoints sync.Map // os ids tratados
		broken := uuid.New()
		reason := "broken on purpose \xff\x00" // o que uma coluna text não aceita não pode impedir de guardar
		f := &Feedback{
			Pool: pool,
			OnAlert: func(ctx context.Context, tx pgx.Tx, ev messages.Event) error {
				if ev.ID == broken {
					return errors.New(reason)
				}
				_, err := tx.Exec(ctx, `INSERT INTO risk_alerts (id, rule, subject_user_id, detected_at) VALUES ($1, 'pass_through', $2, now()) ON CONFLICT DO NOTHING`, ev.ID, person)
				if err != nil {
					return err
				}
				if n := alerts.Add(1); n == 1 {
					// Outra conexão ainda não pode ver a linha, e este erro tem de desfazê-la.
					var visible int
					if err := pool.QueryRow(ctx, `SELECT count(*) FROM risk_alerts`).Scan(&visible); err != nil || visible != 0 {
						t.Errorf("%d rows before the commit, %v", visible, err)
					}
					return errors.New("first time fails")
				}
				return nil
			},
			OnCheckpoint: func(_ context.Context, _ pgx.Tx, ev messages.Event) error { checkpoints.Store(ev.ID, true); return nil },
		}
		defer background(t, func(ctx context.Context) error { return f.Run(ctx, worker.js) })()

		alert, raw := raise(t, risk, alertType, messages.Event{Type: alertType, Data: data})
		eventually(t, 10*time.Second, "alert stored", func() bool { return e.count(t, `SELECT count(*) FROM risk_alerts WHERE id = $1`, alert) == 1 })
		settled(t, worker)
		once := alerts.Load()
		raiseRaw(t, risk, alertType, raw)
		eventually(t, 10*time.Second, "repeated alert treated", func() bool { return alerts.Load() > once })
		checkpoint, _ := raise(t, audit, checkpointType, messages.Event{Type: checkpointType, Data: data})
		settled(t, worker)
		if n := e.count(t, `SELECT count(*) FROM risk_alerts`) + e.count(t, `SELECT count(*) FROM dead_messages WHERE event_id = $1`, alert); n != 1 {
			t.Errorf("the repeated alert left %d rows, want 1", n)
		}

		_, raw = raise(t, risk, alertType, messages.Event{ID: broken, Type: alertType, Data: data})
		eventually(t, 20*time.Second, "failed eight times", func() bool { return e.count(t, dead, broken, raw, "broken on purpose%") == 1 })

		// Mensagens ilegíveis, com bytes que uma coluna text não aceita. A prova forjada pelo risk não chega a OnCheckpoint.
		forged := messages.Event{Type: checkpointType, Data: data}
		before := e.count(t, `SELECT count(*) FROM dead_messages`)
		_, forgedRaw := raise(t, risk, alertType, forged)
		raiseRaw(t, risk, alertType, "not json")
		raiseRaw(t, risk, alertType, "not json")
		raiseRaw(t, risk, alertType, "\xff\x00\"")
		eventually(t, 10*time.Second, "unreadable kept", func() bool { return e.count(t, `SELECT count(*) FROM dead_messages`) == before+4 })
		for payload, want := range map[string]int{forgedRaw: 1, "not json": 2, `"\xff\x00\""`: 1} {
			if got := e.count(t, `SELECT count(*) FROM dead_messages WHERE payload = $1 AND last_error <> ''`, payload); got != want {
				t.Errorf("%s: %d rows, want %d", payload, got, want)
			}
		}
		settled(t, worker)
		if _, ok := checkpoints.LoadAndDelete(checkpoint); !ok {
			t.Error("the checkpoint was not treated")
		}
		checkpoints.Range(func(id, _ any) bool {
			t.Errorf("OnCheckpoint got %v: the risk forged a checkpoint", id)
			return true
		})
	})

	t.Run("the same dead message twice is one row", func(t *testing.T) {
		f := &Feedback{Pool: pool}
		before := e.count(t, `SELECT count(*) FROM dead_messages`)
		for _, id := range []string{"stream:900", "stream:900", "stream:901", uuid.NewString()} {
			if err := f.Dead(t.Context(), id, []byte("x"), "why"); err != nil {
				t.Fatal(err)
			}
		}
		// A posição recomeça se o volume do NATS for refeito: outra mensagem na mesma posição não pode sumir.
		if err := f.Dead(t.Context(), "stream:900", []byte("y"), "why"); err != nil {
			t.Fatal(err)
		}
		if got := e.count(t, `SELECT count(*) FROM dead_messages`) - before; got != 4 {
			t.Errorf("%d rows, want 4", got)
		}
	})

	t.Run("dead again after a replay", func(t *testing.T) {
		f := &Feedback{Pool: pool}
		id := uuid.NewString()
		open := `SELECT count(*) FROM dead_messages WHERE event_id = $1 AND replayed_at IS NULL AND last_error = $2`
		for _, reason := range []string{"first reason", "second reason"} {
			if err := f.Dead(t.Context(), id, []byte("x"), reason); err != nil {
				t.Fatal(err)
			}
			if got := e.count(t, open, id, reason); got != 1 {
				t.Fatalf("%d open rows with the %s, want 1", got, reason)
			}
			if _, err := pool.Exec(t.Context(), `UPDATE dead_messages SET replayed_at = now() WHERE event_id = $1`, id); err != nil {
				t.Fatal(err)
			}
		}
	})

	t.Run("no database", func(t *testing.T) {
		closed := e.pool(t)
		closed.Close()
		err := (&Feedback{Pool: closed}).Dead(t.Context(), uuid.NewString(), []byte("x"), "why")
		if err == nil || strings.Contains(fmt.Sprint(err), "why") {
			t.Errorf("got %v; the message would be confirmed and lost", err)
		}
	})
}
