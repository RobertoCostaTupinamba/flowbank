package messaging

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"flowbank/pkg/messages"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/platform/fault"
	"flowbank/pkg/platform/telemetry"
)

const (
	pollInterval = time.Second
	batchSize    = 500
	sqlTimeout   = 5 * time.Second // o banco já corta em 3 s; este é para quando ele nem responde
)

var tracer = otel.Tracer("flowbank/core/messaging")

// Publisher leva outbox_events ao NATS, em ordem de seq. Uma das conexões de Pool fica com ele.
type Publisher struct {
	Pool *pgxpool.Pool
	JS   jetstream.JetStream

	reported string
}

// Run publica até ctx terminar, e devolve o erro dele. Pode rodar em várias réplicas: só publica a que tem a
// trava, e as outras tentam pegá-la a cada segundo. Com o banco ou o NATS fora, continua tentando. Um evento que
// não sai para a fila, em vez de ser pulado: a lacuna pareceria fraude à auditoria.
func (p *Publisher) Run(ctx context.Context) error {
	for {
		err := p.lead(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		p.report(ctx, err)
		sleep(ctx, pollInterval)
	}
}

// lead tenta pegar a trava e publica enquanto a conexão dela viver. Todo comando passa por essa conexão: quem
// perdeu a trava não consegue mais numerar nem marcar.
func (p *Publisher) lead(ctx context.Context) error {
	conn, err := db.Acquire2s(ctx, p.Pool)
	if err != nil {
		return err
	}
	defer conn.Release()
	limited, cancel := context.WithTimeout(ctx, sqlTimeout)
	defer cancel()
	var leader bool
	err = conn.QueryRow(limited, `SELECT pg_try_advisory_lock(hashtextextended('outbox publisher', 2))`).Scan(&leader)
	if err == nil && !leader {
		return nil
	}
	// Fechar solta a trava e leva embora o SET; por isso a conexão não volta ao conjunto.
	defer func() { _ = conn.Conn().Close(context.WithoutCancel(ctx)) }()
	if err != nil {
		return err
	}
	// Um processo congelado não fecha a conexão. É mais que o maior intervalo normal entre dois comandos: a espera
	// de 5 s pela confirmação do NATS e a pausa de 1 s.
	if _, err := conn.Exec(limited, `SET idle_session_timeout = '15s'`); err != nil {
		return err
	}
	for {
		more, err := p.turn(ctx, conn.Conn())
		if err != nil && (ctx.Err() != nil || conn.Conn().IsClosed()) {
			return err
		}
		p.report(ctx, err)
		if !more && !sleep(ctx, pollInterval) {
			return ctx.Err()
		}
	}
}

// report registra um motivo novo; a cada segundo, o mesmo encheria o log.
func (p *Publisher) report(ctx context.Context, err error) {
	reason := ""
	if err != nil {
		reason = err.Error()
	}
	if reason != "" && reason != p.reported {
		slog.WarnContext(ctx, "publicação parada; tentando de novo", "error", err)
	}
	p.reported = reason
}

// turn numera e publica um lote. more diz se pode haver outro à espera.
func (p *Publisher) turn(ctx context.Context, conn *pgx.Conn) (more bool, err error) {
	ctx, span := tracer.Start(ctx, "publish outbox")
	defer func() { end(span, err) }()
	events, err := number(ctx, conn)
	if err != nil {
		return false, err
	}
	for _, e := range events {
		if err := p.publish(ctx, conn, e); err != nil {
			return false, fmt.Errorf("evento %s: %w", e.ID, err)
		}
	}
	return len(events) == batchSize, nil
}

// number dá o seq aos eventos novos e devolve os próximos a publicar. Um comando só é uma transação só: os
// números valem todos ou nenhum, e o que não valeu é dado de novo.
func number(ctx context.Context, conn *pgx.Conn) ([]messages.Event, error) {
	ctx, cancel := context.WithTimeout(ctx, sqlTimeout)
	defer cancel()
	// published_at IS NULL, que um evento sem seq sempre cumpre, é o que deixa o banco usar outbox_unpublished.
	_, err := conn.Exec(ctx, `
		WITH fresh AS (
			SELECT id FROM outbox_events WHERE seq IS NULL AND published_at IS NULL ORDER BY id LIMIT $1
		), numbered AS (
			SELECT id, (SELECT coalesce(max(seq), 0) FROM outbox_events) + row_number() OVER (ORDER BY id) AS seq FROM fresh
		)
		UPDATE outbox_events o SET seq = numbered.seq FROM numbered WHERE o.id = numbered.id`, batchSize)
	if err != nil {
		return nil, err
	}
	rows, err := conn.Query(ctx, `
		SELECT id, seq, type, occurred_at, coalesce(trace_id, ''), data FROM outbox_events
		 WHERE seq IS NOT NULL AND published_at IS NULL ORDER BY seq LIMIT $1`, batchSize)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (e messages.Event, err error) {
		err = row.Scan(&e.ID, &e.Seq, &e.Type, &e.OccurredAt, &e.TraceID, &e.Data)
		return e, err
	})
}

// publish manda um evento, espera a confirmação e o marca, no trace da operação que o criou. Se cair no meio, ele
// sai de novo com o mesmo id: o broker descarta a cópia por 2 minutos e, depois disso, o leitor a reconhece.
func (p *Publisher) publish(ctx context.Context, conn *pgx.Conn, e messages.Event) (err error) {
	id := e.ID.String()
	ctx, span := tracer.Start(telemetry.WithTraceID(ctx, e.TraceID), "publish "+e.Type,
		trace.WithSpanKind(trace.SpanKindProducer), trace.WithAttributes(attribute.String("event_id", id)))
	defer func() { end(span, err) }()

	body, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if err := fault.Point(ctx, "worker.numbered", id); err != nil {
		return err
	}
	if _, err := p.JS.Publish(ctx, e.Type, body, jetstream.WithMsgID(id)); err != nil { // desiste em 5 s
		return err
	}
	if err := fault.Point(ctx, "worker.published", id); err != nil {
		return err
	}
	limited, cancel := context.WithTimeout(ctx, sqlTimeout)
	defer cancel()
	_, err = conn.Exec(limited, `UPDATE outbox_events SET published_at = clock_timestamp() WHERE id = $1`, e.ID)
	return err
}

func end(span trace.Span, err error) {
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
	}
	span.End()
}
