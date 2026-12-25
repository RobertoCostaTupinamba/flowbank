package messaging

import (
	"bytes"
	"context"
	"strconv"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"

	"flowbank/pkg/messages"
	"flowbank/pkg/platform/bus"
	"flowbank/pkg/platform/db"
)

const feedbackReader = "core"

// Feedback lê o que o risk e o audit devolvem ao core. É um bus.Handler.
//
// A função de cada tipo grava o efeito em tx, que pode ser refeita, e reconhece a repetição pela chave da linha
// que grava. O que não tem função vai para dead_messages, de onde pode ser reprocessado.
type Feedback struct {
	Pool                  *pgxpool.Pool
	OnAlert, OnCheckpoint func(ctx context.Context, tx pgx.Tx, e messages.Event) error
}

// Run lê até ctx terminar, e devolve o erro dele.
func (f *Feedback) Run(ctx context.Context, js jetstream.JetStream) error {
	return bus.Read(ctx, js, "FEEDBACK", feedbackReader, f)
}

// Handle entrega o evento à função do tipo dele.
func (f *Feedback) Handle(ctx context.Context, e messages.Event) error {
	treat := map[string]func(context.Context, pgx.Tx, messages.Event) error{
		"risk.alert.raised.v1":       f.OnAlert,
		"audit.checkpoint.signed.v1": f.OnCheckpoint,
	}[e.Type]
	if treat == nil {
		return f.Dead(ctx, e.ID.String(), e.Raw, "sem tratamento para "+e.Type)
	}
	return db.InTx(ctx, f.Pool, func(tx pgx.Tx) error { return treat(ctx, tx, e) })
}

// Dead guarda a mensagem em dead_messages. A coluna event_id só aceita uuid: o de uma mensagem ilegível é
// calculado da posição e do conteúdo, para que a repetição seja a mesma linha e outra mensagem, não. A que morre de
// novo depois de reprocessada volta a ficar em aberto, com a causa nova.
func (f *Feedback) Dead(ctx context.Context, eventID string, raw []byte, lastErr string) error {
	id, err := uuid.Parse(eventID)
	if err != nil {
		id = uuid.NewSHA1(uuid.Nil, append([]byte(eventID+"\n"), raw...))
	}
	payload := string(raw)
	if !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 { // text não aceita; entre aspas, nada se perde
		payload = strconv.QuoteToASCII(payload)
	}
	return db.InTx(ctx, f.Pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO dead_messages (event_id, consumer, payload, last_error) VALUES ($1, $2, $3, $4)
			ON CONFLICT (event_id, consumer) DO UPDATE SET replayed_at = NULL, last_error = EXCLUDED.last_error`, id, feedbackReader, payload, lastErr)
		return err
	})
}
