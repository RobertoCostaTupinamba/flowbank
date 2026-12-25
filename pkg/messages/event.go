// Package messages tem o que os serviços trocam: o envelope dos eventos e a assinatura dos webhooks.
package messages

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// Event é o envelope de api/events.schema.json. Só os eventos do core têm Seq: nos do risk e do audit ela é 0
// e vai como null, assim como um TraceID vazio.
type Event struct {
	ID         uuid.UUID       `json:"id"`
	Seq        int64           `json:"seq"`
	Type       string          `json:"type"`
	OccurredAt time.Time       `json:"occurred_at"`
	TraceID    string          `json:"trace_id"`
	Data       json.RawMessage `json:"data"`

	// Raw é o texto exato que chegou do broker, para quem precisa guardá-lo ou calcular o hash dele. Não vai no JSON.
	Raw []byte `json:"-"`
}

// MarshalJSON escreve null onde o esquema não aceita o valor vazio do Go.
func (e Event) MarshalJSON() ([]byte, error) {
	envelope := struct {
		ID         uuid.UUID       `json:"id"`
		Seq        *int64          `json:"seq"`
		Type       string          `json:"type"`
		OccurredAt time.Time       `json:"occurred_at"`
		TraceID    *string         `json:"trace_id"`
		Data       json.RawMessage `json:"data"`
	}{ID: e.ID, Type: e.Type, OccurredAt: e.OccurredAt.UTC(), Data: e.Data}
	if e.Seq != 0 {
		envelope.Seq = &e.Seq
	}
	if e.TraceID != "" {
		envelope.TraceID = &e.TraceID
	}
	return json.Marshal(envelope)
}
