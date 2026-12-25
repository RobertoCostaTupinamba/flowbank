package notifications

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"

	"flowbank/pkg/messages"
	"flowbank/pkg/platform/bus"
	"flowbank/pkg/platform/process"
)

const readerName = "notifications"

// Loops são os trabalhos deste módulo no core-worker: o leitor de avisos. É chamado uma vez, ao iniciar o
// processo. Um erro impede o início.
func Loops(pool *pgxpool.Pool, js jetstream.JetStream) ([]process.Loop, error) {
	return []process.Loop{{Name: "o leitor de avisos", Run: func(ctx context.Context) error {
		return bus.Read(ctx, js, "CORE", readerName, reader{pool})
	}}}, nil
}

// reader grava os avisos de cada evento. É um bus.Handler.
type reader struct{ pool *pgxpool.Pool }

// fact é o que os avisos usam do data de cada evento.
type fact struct {
	ID                uuid.UUID  `json:"id"`
	Type              string     `json:"type"`
	Status            string     `json:"status"`
	Kind              string     `json:"kind"`
	Action            string     `json:"action"`
	UserID            *uuid.UUID `json:"user_id"`
	SourceUserID      *uuid.UUID `json:"source_user_id"`
	DestinationUserID *uuid.UUID `json:"destination_user_id"`
	TransactionID     *uuid.UUID `json:"transaction_id"`
	TargetUserID      *uuid.UUID `json:"target_user_id"`
	TargetWalletID    *uuid.UUID `json:"target_wallet_id"`
	SubjectUserID     *uuid.UUID `json:"subject_user_id"`
	Process           string     `json:"process"`
}

// Os atos aplicados que avisam alguém.
var actionKinds = map[string]string{
	"freeze_wallet": "wallet_frozen", "unfreeze_wallet": "wallet_unfrozen",
	"lower_limit": "limit_changed", "raise_limit": "limit_changed", "reset_second_factor": "security_changed",
}

var securityKinds = map[string]string{
	"password_changed": "security_changed", "second_factor_enabled": "security_changed",
	"second_factor_replaced": "security_changed", "second_factor_disabled": "security_changed",
	"limit_lowered": "limit_changed",
}

// Handle grava os avisos do evento. A repetição é reconhecida por (event_id, user_id), que não se repete.
func (r reader) Handle(ctx context.Context, e messages.Event) error {
	var f fact
	if err := json.Unmarshal(e.Data, &f); err != nil {
		return err
	}
	switch e.Type {
	case "core.transaction.recorded.v1":
		switch {
		case f.Status != "completed":
		case f.Type == "deposit":
			return r.notify(ctx, e, f.DestinationUserID, "deposit_credited", &f.ID)
		case f.Type == "transfer" && (f.SourceUserID == nil || f.DestinationUserID == nil || *f.SourceUserID != *f.DestinationUserID):
			return r.notify(ctx, e, f.DestinationUserID, "transfer_received", &f.ID)
		}
	case "core.deposit.changed.v1":
		switch f.Status {
		case "declined", "expired", "under_review":
			return r.notify(ctx, e, f.UserID, "deposit_failed", nil)
		}
	case "core.reversal_request.changed.v1":
		kind := "reversal_" + f.Status
		if f.Status == "pending" {
			kind = "reversal_requested"
		}
		_, err := r.pool.Exec(ctx, `INSERT INTO notifications (user_id, event_id, kind, transaction_id)
			SELECT a.user_id, $1, $2, t.id FROM transactions t
			  JOIN accounts a ON a.id IN (t.source_account_id, t.destination_account_id)
			 WHERE t.id = $3 ON CONFLICT (event_id, user_id) DO NOTHING`, e.ID, kind, f.TransactionID)
		return err
	case "core.admin_action.changed.v1":
		kind := actionKinds[f.Kind]
		switch {
		case f.Status != "applied" || kind == "":
		case f.TargetWalletID != nil:
			_, err := r.pool.Exec(ctx, `INSERT INTO notifications (user_id, event_id, kind)
				SELECT user_id, $1, $2 FROM accounts WHERE id = $3 ON CONFLICT (event_id, user_id) DO NOTHING`, e.ID, kind, f.TargetWalletID)
			return err
		default:
			return r.notify(ctx, e, f.TargetUserID, kind, nil)
		}
	case "core.security.recorded.v1":
		// Pelo core_admin, a conta é a do próprio administrador, que não tem onde ler avisos.
		if kind := securityKinds[f.Action]; kind != "" && f.Process != "core_admin" {
			return r.notify(ctx, e, f.SubjectUserID, kind, nil)
		}
	}
	return nil
}

// notify grava um aviso. Sem pessoa, falha, e o evento vira mensagem morta de propósito: o banco não gera um assim, então,
// se aparecer, é defeito, e deve alarmar.
func (r reader) notify(ctx context.Context, e messages.Event, user *uuid.UUID, kind string, transaction *uuid.UUID) error {
	_, err := r.pool.Exec(ctx, `INSERT INTO notifications (user_id, event_id, kind, transaction_id) VALUES ($1, $2, $3, $4)
		ON CONFLICT (event_id, user_id) DO NOTHING`, user, e.ID, kind, transaction)
	return err
}

// Dead guarda a mensagem em dead_messages, como messaging.Feedback.Dead faz para o leitor "core". A coluna event_id
// só aceita uuid: o de uma mensagem ilegível sai da posição e do conteúdo.
func (r reader) Dead(ctx context.Context, eventID string, raw []byte, lastErr string) error {
	id, err := uuid.Parse(eventID)
	if err != nil {
		id = uuid.NewSHA1(uuid.Nil, append([]byte(eventID+"\n"), raw...))
	}
	payload := string(raw)
	if !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 { // text não aceita; entre aspas, nada se perde
		payload = strconv.QuoteToASCII(payload)
	}
	_, err = r.pool.Exec(ctx, `INSERT INTO dead_messages (event_id, consumer, payload, last_error) VALUES ($1, $2, $3, $4)
		ON CONFLICT (event_id, consumer) DO UPDATE SET replayed_at = NULL, last_error = EXCLUDED.last_error`, id, readerName, payload, lastErr)
	return err
}
