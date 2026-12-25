package deposits

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"

	"flowbank/core/internal/deposits/providerclient"
	"flowbank/core/internal/web"
	"flowbank/pkg/messages"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/platform/fault"
	"flowbank/pkg/platform/process"
	"flowbank/pkg/platform/secrets"
	"flowbank/pkg/platform/telemetry"
)

const (
	maxWebhook  = 16 << 10
	maxAge      = 5 * time.Minute
	maxAttempts = 8
)

var (
	errBadWebhook = web.Problem{Status: http.StatusBadRequest, Code: "invalid_request", Title: "Não foi possível entender o aviso."}
	errUnsigned   = web.Problem{Status: http.StatusUnauthorized, Code: "unauthenticated", Title: "A assinatura do aviso não confere."}

	errUnknownDeposit = errors.New("o aviso é de um depósito que não existe")
)

// verifier confere a assinatura dos avisos, ao receber e de novo ao processar.
type verifier struct {
	keys        []ed25519.PublicKey
	destination string
}

// newVerifier lê as chaves de webhook.pub: durante uma troca, o arquivo tem as duas, uma depois da outra.
func newVerifier() (v verifier, err error) {
	if v.destination, err = process.WebhookDestination(); err != nil {
		return v, err
	}
	rest, err := secrets.Read("webhook.pub")
	if err != nil {
		return v, err
	}
	for block, rest := pem.Decode(rest); block != nil; block, rest = pem.Decode(rest) {
		parsed, _ := x509.ParsePKIXPublicKey(block.Bytes)
		key, ok := parsed.(ed25519.PublicKey)
		if !ok {
			return v, errors.New("webhook.pub: há uma chave que não é Ed25519 em PEM")
		}
		v.keys = append(v.keys, key)
	}
	if len(v.keys) == 0 {
		return v, errors.New("webhook.pub: nenhuma chave no arquivo")
	}
	return v, nil
}

func (v verifier) valid(id string, at time.Time, body []byte, signature string) bool {
	return messages.VerifyWebhook(v.keys, v.destination, id, at, body, signature)
}

// notice é o que o provedor diz de uma cobrança, em um aviso ou em resposta a uma consulta.
type notice struct {
	reference uuid.UUID
	status    providerclient.ChargeStatus
	cents     int64
}

// readNotice lê o corpo de um aviso. O erro não repete nada dele.
func readNotice(body []byte) (notice, error) {
	var content struct {
		Type string `json:"type"`
		Data struct {
			Reference   uuid.UUID `json:"reference"`
			AmountCents int64     `json:"amount_cents"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &content) != nil || content.Data.Reference == uuid.Nil || content.Data.AmountCents < 1 {
		return notice{}, errors.New("o corpo do aviso é ilegível")
	}
	name, known := strings.CutPrefix(content.Type, "charge.")
	status := providerclient.ChargeStatus(name)
	if !known || status == lost { // lost é conclusão do core: nenhum aviso pode dizê-la
		status = ""
	}
	return notice{content.Data.Reference, status, content.Data.AmountCents}, nil
}

// WebhookHandler recebe os avisos do provedor: confere, guarda com os bytes exatos e só então responde 204. Quem os
// processa é um laço. É chamado uma vez, ao iniciar o processo. Um erro impede o início.
func WebhookHandler(pool *pgxpool.Pool) (http.Handler, error) {
	v, err := newVerifier()
	if err != nil {
		return nil, err
	}
	rejected, err := otel.Meter("flowbank/core/deposits").Int64Counter("flowbank.webhooks.rejected")
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", web.NotFound)
	mux.HandleFunc("POST /webhooks/provider", func(w http.ResponseWriter, r *http.Request) {
		body, bodyErr := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhook))
		id, signature := r.Header.Get("Webhook-Id"), r.Header.Get("Webhook-Signature")
		seconds, timeErr := strconv.ParseInt(r.Header.Get("Webhook-Timestamp"), 10, 64)
		at := time.Unix(seconds, 0)
		if bodyErr != nil || timeErr != nil || id == "" || signature == "" || time.Since(at).Abs() > maxAge {
			web.WriteError(w, r, errBadWebhook)
			return
		}
		if !v.valid(id, at, body, signature) {
			rejected.Add(r.Context(), 1)
			slog.WarnContext(r.Context(), "aviso do provedor com assinatura recusada")
			web.WriteError(w, r, errUnsigned)
			return
		}
		if _, err := readNotice(body); err != nil || !utf8.ValidString(id+signature) {
			web.WriteError(w, r, errBadWebhook)
			return
		}
		err := db.InTx(r.Context(), pool, func(tx pgx.Tx) error {
			_, err := tx.Exec(r.Context(), `INSERT INTO webhook_inbox (webhook_id, body, signed_at, signature) VALUES ($1, $2, $3, $4)
				ON CONFLICT (webhook_id) DO NOTHING`, id, body, at, signature)
			return err
		})
		if err != nil {
			web.WriteError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	// O provedor está fora do sistema: o trace_id é sempre nosso.
	return otelhttp.NewHandler(process.TimeLimit(otelhttp.RouteMiddleware(mux)), "http", otelhttp.WithRouteTracking(),
		otelhttp.WithPublicEndpointFn(func(*http.Request) bool { return true })), nil
}

type webhook struct {
	id, signature string
	body          []byte
	at            time.Time
	attempts      int
}

// processWebhook trata um aviso guardado. A tentativa é contada antes, em outra transação: um aviso que derruba o
// processo também chega ao fim.
func (w *worker) processWebhook(ctx context.Context) (found bool, err error) {
	var a webhook
	err = db.InTx(ctx, w.pool, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			UPDATE webhook_inbox SET attempts = attempts + 1, next_attempt_at = clock_timestamp() + $1::interval * 2 ^ attempts
			 WHERE webhook_id = (SELECT webhook_id FROM webhook_inbox WHERE status = 'pending' AND next_attempt_at <= clock_timestamp()
			                      ORDER BY next_attempt_at LIMIT 1 FOR UPDATE SKIP LOCKED)
			RETURNING webhook_id, signature, body, signed_at, attempts`, w.retry).Scan(&a.id, &a.signature, &a.body, &a.at, &a.attempts)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err = w.treat(ctx, a); err == nil {
		return true, nil
	}
	status, level := "pending", slog.LevelWarn
	if a.attempts >= maxAttempts || errors.Is(err, errUnknownDeposit) {
		status, level = "dead", slog.LevelError
	}
	reason := telemetry.SafeText(err)
	slog.Log(ctx, level, "aviso do provedor não processado", "webhook_id", a.id, "attempt", a.attempts, "status", status, "error", reason)
	return true, db.InTx(ctx, w.pool, func(tx pgx.Tx) error {
		// Se só a resposta do COMMIT se perdeu, ele já está 'processed' e fica assim.
		_, err := tx.Exec(ctx, "UPDATE webhook_inbox SET status = $2, last_error = $3 WHERE webhook_id = $1 AND status = 'pending'", a.id, status, reason)
		return err
	})
}

func (w *worker) treat(ctx context.Context, a webhook) error {
	if a.attempts > maxAttempts {
		return errors.New("o processo caiu em todas as tentativas")
	}
	if err := fault.Point(ctx, "worker.webhook_claimed", a.id); err != nil {
		return err
	}
	// Sem o prazo de chegada: ele valeu ao receber, e o core pode ter ficado parado desde então.
	if !w.valid(a.id, a.at, a.body, a.signature) {
		return errors.New("a assinatura do aviso guardado não confere")
	}
	n, err := readNotice(a.body)
	if err != nil {
		return err
	}
	return w.settle(ctx, n, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE webhook_inbox SET status = 'processed', last_error = NULL WHERE webhook_id = $1", a.id)
		return err
	})
}
