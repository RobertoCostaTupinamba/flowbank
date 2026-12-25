package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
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

// Handler trata os eventos de um leitor. O ctx dos dois métodos continua o trace do evento.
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
	stop := keepAlive(msg, beat)
	switch {
	case problem != "":
		id = fmt.Sprintf("stream:%d", position)
		err = r.bury(ctx, id, msg.Data(), problem)
	case failed:
		reason, known := r.lastErrs[position]
		if !known { // falhou em outro processo, ou derrubou este
			reason = fmt.Sprintf("%d entregas sem confirmação: o processo caiu ou o erro está no log de outro", maxFailures)
		}
		err = r.bury(ctx, id, msg.Data(), reason)
	default:
		err = r.handle(ctx, event)
	}
	stop()

	if err == nil {
		delete(r.lastErrs, position)
		return msg.Ack()
	}
	if ctx.Err() != nil { // o processo está saindo; não é falha do evento, e outro pode pegá-lo já
		return msg.Nak()
	}
	reason := safeText(err)
	r.lastErrs[position] = reason
	span.SetStatus(codes.Error, reason)
	slog.WarnContext(ctx, "evento não tratado", "reader", r.reader, "event_id", id, "type", msg.Subject(), "delivery", meta.NumDelivered, "error", reason)
	if meta.NumDelivered == maxFailures { // a próxima entrega só o guarda: não há por que esperar
		return msg.Nak()
	}
	return nil // sem confirmação, o broker entrega de novo depois da espera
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

// keepAlive avisa o broker de que o evento ainda está sendo tratado, para a entrega não vencer no meio.
func keepAlive(msg jetstream.Msg, every time.Duration) (stop func()) {
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				_ = msg.InProgress() // sem broker, a entrega vence e o evento volta
			case <-done:
				return
			}
		}
	}()
	return func() { close(done) }
}

// safeText tira o texto dos erros que repetem o valor de um parâmetro, que pode ser dado de uma pessoa: a classe
// 22 do PostgreSQL e o que o pgx não consegue codificar. Procura no texto porque db.InTx nem sempre guarda a causa.
func safeText(err error) string {
	text := err.Error()
	if _, after, found := strings.Cut(text, "(SQLSTATE 22"); found && len(after) >= 3 {
		return "o banco recusou um valor (SQLSTATE 22" + after[:3] + ")"
	}
	if strings.Contains(text, "failed to encode args[") {
		return "um parâmetro não pôde ser codificado para o banco"
	}
	return text
}
