package charges

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"flowbank/pkg/messages"
	"flowbank/pkg/platform/telemetry"
)

const (
	maxWait   = 10 * time.Minute
	giveUp    = 24 * time.Hour
	never     = "9999" // next_attempt_at do aviso abandonado: depois de qualquer hora
	batch     = 20
	sendLimit = 10 * time.Second
)

// Sender entrega os avisos gravados. Vence também as cobranças sem ninguém pedir.
type Sender struct {
	store            Store
	url, destination string
	keys             []ed25519.PrivateKey
	base             time.Duration
	client           *http.Client
}

// NewSender envia para url, confiando só no que tlsConfig confia, e repete a partir de base.
func NewSender(store Store, url, destination string, keys []ed25519.PrivateKey, base time.Duration, tlsConfig *tls.Config) *Sender {
	return &Sender{store, url, destination, keys, base, &http.Client{
		Timeout:       sendLimit,
		Transport:     &http.Transport{TLSClientConfig: tlsConfig},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

type delivery struct {
	id, body string
	attempts int
}

// Run trabalha até ctx terminar. Um erro é registrado e não o para: o que ficou é tentado de novo.
func (s *Sender) Run(ctx context.Context) error {
	tick := time.NewTicker(min(s.base, 500*time.Millisecond))
	defer tick.Stop()
	for {
		if err := s.pass(ctx); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "webhooks não enviados", "error", telemetry.SafeText(err))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

func (s *Sender) pass(ctx context.Context) error {
	var due []delivery
	err := s.store.write(ctx, func(tx *sql.Tx, now time.Time) error {
		due = nil
		// Antes de escolher o lote, e de uma vez: o que passou de 24 h, como depois de uma parada, não é assinado nem
		// chega ao destino, e uma fila antiga grande não atrasa os recentes.
		stale, err := tx.ExecContext(ctx, "UPDATE webhook_deliveries SET next_attempt_at = ? WHERE delivered_at IS NULL AND next_attempt_at < ? AND unixepoch(json_extract(body, '$.timestamp')) < ?",
			never, never, now.Add(-giveUp).Unix())
		if err != nil {
			return err
		}
		if n, err := stale.RowsAffected(); err != nil {
			return err
		} else if n > 0 {
			slog.WarnContext(ctx, "webhooks abandonados depois de 24 h", "count", n)
		}
		rows, err := tx.QueryContext(ctx, "SELECT id, body, attempts FROM webhook_deliveries WHERE delivered_at IS NULL AND next_attempt_at <= ? ORDER BY next_attempt_at LIMIT ?",
			now.Format(stamp), batch)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var d delivery
			if err := rows.Scan(&d.id, &d.body, &d.attempts); err != nil {
				return err
			}
			due = append(due, d)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	// Juntos, para que um destino lento não atrase um aviso atrás do outro.
	var wg sync.WaitGroup
	for _, d := range due {
		wg.Go(func() {
			if err := s.record(ctx, d, s.send(ctx, d)); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "resultado de webhook não gravado", "webhook_id", d.id, "error", telemetry.SafeText(err))
			}
		})
	}
	wg.Wait()
	return nil
}

// send assina com a hora desta tentativa.
func (s *Sender) send(ctx context.Context, d delivery) error {
	at, body := time.Now(), []byte(d.body)
	signatures := make([]string, len(s.keys))
	for i, key := range s.keys {
		signatures[i] = messages.SignWebhook(key, s.destination, d.id, at, body)
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url, strings.NewReader(d.body))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("webhook-id", d.id)
	r.Header.Set("webhook-timestamp", strconv.FormatInt(at.Unix(), 10))
	r.Header.Set("webhook-signature", strings.Join(signatures, " "))
	response, err := s.client.Do(r)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4<<10))
	_ = response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return fmt.Errorf("resposta %d", response.StatusCode)
	}
	return nil
}

func (s *Sender) record(ctx context.Context, d delivery, failure error) error {
	if failure != nil && ctx.Err() != nil {
		return nil // o processo está parando: a tentativa não conta
	}
	var happened struct {
		Timestamp time.Time `json:"timestamp"`
	}
	if err := json.Unmarshal([]byte(d.body), &happened); err != nil {
		return err
	}
	return s.store.write(ctx, func(tx *sql.Tx, now time.Time) error {
		if failure == nil {
			_, err := tx.ExecContext(ctx, "UPDATE webhook_deliveries SET attempts = attempts + 1, delivered_at = ?, last_error = NULL WHERE id = ?", now.Format(stamp), d.id)
			return err
		}
		next := never
		if at, again := retryAt(d.attempts+1, s.base, now, happened.Timestamp); again {
			next = at.Format(stamp)
		} else {
			slog.WarnContext(ctx, "webhook abandonado depois de 24 h", "webhook_id", d.id)
		}
		slog.WarnContext(ctx, "webhook não entregue", "webhook_id", d.id, "attempt", d.attempts+1, "error", telemetry.SafeText(failure))
		_, err := tx.ExecContext(ctx, "UPDATE webhook_deliveries SET attempts = attempts + 1, next_attempt_at = ?, last_error = ? WHERE id = ?",
			next, telemetry.SafeText(failure), d.id)
		return err
	})
}

// retryAt diz quando tentar de novo depois de attempts falhas: base, dobrando até 10 min, por 24 h desde o fato, e nunca
// antes do próximo segundo.
func retryAt(attempts int, base time.Duration, now, happened time.Time) (time.Time, bool) {
	wait := base
	for i := 1; i < attempts && wait < maxWait; i++ {
		wait *= 2
	}
	next := now.Add(min(wait, maxWait))
	// O horário assinado tem resolução de segundos, e o Ed25519 repetiria a assinatura no mesmo segundo.
	if second := now.Truncate(time.Second).Add(time.Second); next.Before(second) {
		next = second
	}
	return next, !next.After(happened.Add(giveUp))
}
