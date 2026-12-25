package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"flowbank/pkg/messages"
	"flowbank/pkg/platform/fault"
	"flowbank/pkg/platform/telemetry"
)

const (
	handleTimeout = 8 * time.Second // o de uma operação, como em db.InTx
	maxLastErrs   = 100             // mais que as 64 entregas que um leitor tem ao mesmo tempo
)

// Handler trata os eventos de um leitor. O ctx dos dois métodos continua o trace do evento e termina em 8 s:
// quem não volta até lá falhou, e o evento é entregue de novo, talvez a outra réplica.
type Handler interface {
	// Handle grava o efeito e a marca do evento na mesma transação. O mesmo evento pode chegar mais de uma vez:
	// quem o reconhece, pelo id, é Handle. Um erro faz o evento voltar depois da espera.
	Handle(ctx context.Context, e messages.Event) error
	// Dead guarda o que não será tratado: a nona entrega ou, com eventID "stream:<posição>", uma mensagem
	// ilegível. raw é o texto exato, que pode nem ser UTF-8. Um erro faz a mensagem voltar: nada é descartado.
	Dead(ctx context.Context, eventID string, raw []byte, lastErr string) error
}

// Read entrega a h os eventos do leitor até ctx terminar, e devolve o erro dele. Com o broker fora ou o leitor
// ainda por criar, continua tentando.
//
// Pede um evento por vez: assim, uma queda gasta a entrega só do evento que a causou. Os que esperam por nova
// tentativa não seguram os seguintes, até o limite do leitor. As esperas são as de RetryDelays, gravadas no
// leitor por quem o criou, e valem igualmente para erro e para queda, porque nos dois casos falta a confirmação.
func Read(ctx context.Context, js jetstream.JetStream, stream, reader string, h Handler) error {
	r := &reading{stream: stream, reader: reader, handler: h, lastErrs: map[uint64]string{}}
	for {
		err := r.consume(ctx, js)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err.Error() != r.reported { // a cada segundo, o mesmo motivo encheria o log
			r.reported = err.Error()
			slog.WarnContext(ctx, "leitura parada; tentando de novo", "reader", reader, "error", err)
		}
		select {
		case <-time.After(reconnectWait):
		case <-ctx.Done():
		}
	}
}

type reading struct {
	stream, reader string
	handler        Handler
	lastErrs       map[uint64]string // por posição no fluxo: o erro que Dead recebe é o da entrega anterior
	reported       string
}

// consume só volta quando não consegue falar com o broker.
func (r *reading) consume(ctx context.Context, js jetstream.JetStream) error {
	consumer, err := js.Consumer(ctx, r.stream, r.reader)
	if err != nil {
		return err
	}
	for {
		msg, err := consumer.Next(jetstream.FetchContext(ctx)) // sem evento, espera 30 s
		if err != nil && !errors.Is(err, nats.ErrTimeout) {
			return err
		}
		r.reported = ""
		if err != nil {
			continue
		}
		if err := r.receive(ctx, msg, consumer.CachedInfo().Config.AckWait/3); err != nil {
			return err
		}
	}
}

func (r *reading) receive(ctx context.Context, msg jetstream.Msg, beat time.Duration) error {
	meta, err := msg.Metadata()
	if err != nil {
		return err
	}
	event, problem := parse(msg)
	ctx, span := otel.Tracer("flowbank/bus").Start(telemetry.WithTraceID(ctx, event.TraceID), "receive "+msg.Subject(),
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(attribute.String("reader", r.reader), attribute.String("event_id", event.ID.String())))
	defer span.End()

	position, failed := meta.Sequence.Stream, meta.NumDelivered > maxFailures
	id := event.ID.String()
	if problem != "" {
		id = fmt.Sprintf("stream:%d", position)
	}
	limited, cancel := context.WithTimeout(ctx, handleTimeout)
	defer cancel()
	go r.keepAlive(limited, msg, id, beat)
	switch {
	case problem != "":
		err = r.bury(limited, id, msg.Data(), problem)
	case failed:
		reason, known := r.lastErrs[position]
		if !known { // falhou em outro processo, ou derrubou este
			reason = fmt.Sprintf("%d entregas sem confirmação: o processo caiu ou o erro está no log de outro", maxFailures)
		}
		err = r.bury(limited, id, msg.Data(), reason)
	default:
		err = r.handle(limited, event)
	}
	cancel()

	if err == nil {
		delete(r.lastErrs, position)
		return msg.Ack()
	}
	if ctx.Err() != nil { // o processo está saindo; não é falha do evento, e outro pode pegá-lo já
		return msg.Nak()
	}
	reason := safeText(err)
	if problem == "" && !failed { // ao falhar em guardar, o motivo a guardar continua o do evento
		r.remember(position, reason)
	}
	span.SetStatus(codes.Error, reason)
	slog.WarnContext(ctx, "evento não tratado", "reader", r.reader, "event_id", id, "type", msg.Subject(), "delivery", meta.NumDelivered, "error", reason)
	if meta.NumDelivered == maxFailures { // a próxima entrega só o guarda: não há por que esperar
		return msg.Nak()
	}
	return nil // sem confirmação, o broker entrega de novo depois da espera
}

// remember guarda o erro da última entrega. Se a outra réplica concluir o evento, ninguém o apaga aqui: por isso o
// limite, que tira o mais antigo.
func (r *reading) remember(position uint64, reason string) {
	r.lastErrs[position] = reason
	if len(r.lastErrs) > maxLastErrs {
		delete(r.lastErrs, slices.Min(slices.Collect(maps.Keys(r.lastErrs))))
	}
}

func (r *reading) handle(ctx context.Context, e messages.Event) error {
	if err := fault.Point(ctx, "consumer.received", e.ID.String()); err != nil {
		return err
	}
	if err := r.handler.Handle(ctx, e); err != nil {
		return err
	}
	return fault.Point(ctx, "consumer.before_ack", e.ID.String())
}

func (r *reading) bury(ctx context.Context, id string, raw []byte, reason string) error {
	if err := r.handler.Dead(ctx, id, raw, reason); err != nil {
		return err
	}
	slog.ErrorContext(ctx, "mensagem morta", "reader", r.reader, "event_id", id, "last_error", reason)
	return nil
}

// parse devolve o evento ou o problema, sem repetir o conteúdo, que vai inteiro para as mensagens mortas.
func parse(msg jetstream.Msg) (e messages.Event, problem string) {
	err := json.Unmarshal(msg.Data(), &e)
	if err != nil || e.ID == uuid.Nil || e.OccurredAt.IsZero() || len(e.Data) == 0 || e.Data[0] != '{' {
		return messages.Event{}, "ilegível: não segue o envelope de api/events.schema.json"
	}
	if e.Type != msg.Subject() { // a permissão do broker é por assunto: o type sozinho não prova quem mandou
		return messages.Event{}, "ilegível: o type não é o assunto em que a mensagem chegou"
	}
	e.Raw = msg.Data()
	return e, ""
}

// keepAlive avisa o broker de que o evento ainda está sendo tratado, para a entrega não vencer no meio. Para quando
// ctx termina: se foi pelo prazo, a entrega vence, mesmo que o tratamento nunca volte.
func (r *reading) keepAlive(ctx context.Context, msg jetstream.Msg, id string, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			_ = msg.InProgress() // sem broker, a entrega vence e o evento volta
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				slog.WarnContext(ctx, "o tratamento passou do prazo; o evento vai voltar", "reader", r.reader, "event_id", id)
			}
			return
		}
	}
}

// safeText tira o texto dos erros que repetem o valor de um parâmetro, que pode ser dado de uma pessoa: a classe
// 22 do PostgreSQL e o que o pgx não consegue codificar. Procura no texto porque db.InTx nem sempre guarda a causa.
// Troca também o que uma coluna text não aceita, que impediria de guardar a mensagem morta.
func safeText(err error) string {
	text := strings.ReplaceAll(strings.ToValidUTF8(err.Error(), "\uFFFD"), "\x00", "\uFFFD")
	if _, after, found := strings.Cut(text, "(SQLSTATE 22"); found && len(after) >= 3 {
		return "o banco recusou um valor (SQLSTATE 22" + after[:3] + ")"
	}
	if strings.Contains(text, "failed to encode args[") {
		return "um parâmetro não pôde ser codificado para o banco"
	}
	return text
}
