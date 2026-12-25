package deposits

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"

	"flowbank/core/internal/deposits/providerclient"
	"flowbank/core/internal/ledger"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/platform/fault"
	"flowbank/pkg/platform/process"
	"flowbank/pkg/platform/telemetry"
)

// lost não é do contrato: a cobrança que o core já guardou sumiu do provedor.
const lost providerclient.ChargeStatus = "lost"

type worker struct {
	verifier
	provider
	pool              *pgxpool.Pool
	retry, fast, slow time.Duration
}

// Loops são os trabalhos deste módulo no core-worker: a cobrança, os avisos recebidos e a consulta ao provedor. É
// chamado uma vez, ao iniciar o processo. Um erro impede o início.
func Loops(pool *pgxpool.Pool, _ jetstream.JetStream) ([]process.Loop, error) {
	w := &worker{pool: pool}
	errs := make([]error, 5)
	w.verifier, errs[0] = newVerifier()
	w.provider, errs[1] = newProvider()
	w.retry, errs[2] = process.Interval("RETRY_BASE", 2*time.Second)
	w.fast, errs[3] = process.Interval("PROVIDER_POLL_FAST", 2*time.Minute)
	w.slow, errs[4] = process.Interval("PROVIDER_POLL_SLOW", 10*time.Minute)
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return []process.Loop{
		w.loop("a criação de cobranças", w.createCharge),
		w.loop("o processamento dos avisos do provedor", w.processWebhook),
		w.loop("a consulta ao provedor", w.checkCharge),
	}, nil
}

// loop repete step enquanto houver o que fazer e, sem nada, a cada segundo. O erro de um item é registrado por step; o
// que ele devolve é do banco e só vai para o log quando muda.
func (w *worker) loop(name string, step func(context.Context) (found bool, err error)) process.Loop {
	return process.Loop{Name: name, Run: func(ctx context.Context) error {
		last := ""
		for {
			found, err := step(ctx)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			reason := telemetry.SafeText(err)
			if err != nil && reason != last {
				slog.WarnContext(ctx, name+" falhou; tentando de novo", "error", reason)
			}
			last = reason
			if found && err == nil {
				continue
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(min(w.retry, time.Second)):
			}
		}
	}}
}

type deposit struct {
	id    uuid.UUID
	cents int64
	trace string
}

// due reserva o próximo depósito em status, já marcando quando será a vez seguinte: se o processo cair, ele volta
// sozinho. Dois core-worker podem repetir o mesmo, sem dano. Sem nenhum, o erro é pgx.ErrNoRows.
func (w *worker) due(ctx context.Context, status string) (d deposit, err error) {
	err = db.InTx(ctx, w.pool, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			UPDATE deposits SET attempts = attempts + 1, next_check_at = clock_timestamp() + CASE
			         WHEN status = 'requested' THEN least($2::interval * 2 ^ least(attempts, 20), interval '5 minutes')
			         WHEN created_at > clock_timestamp() - interval '1 hour' THEN $3::interval ELSE $4::interval END
			 WHERE id = (SELECT id FROM deposits WHERE status = $1 AND next_check_at <= clock_timestamp()
			              ORDER BY next_check_at LIMIT 1 FOR UPDATE SKIP LOCKED)
			RETURNING id, amount_cents, trace_id`, status, w.retry, w.fast, w.slow).Scan(&d.id, &d.cents, &d.trace)
	})
	return d, err
}

// createCharge pede a cobrança de um depósito e guarda onde pagar.
func (w *worker) createCharge(ctx context.Context) (found bool, err error) {
	d, err := w.due(ctx, "requested")
	if err != nil {
		return false, ignoreNoRows(err)
	}
	ctx = telemetry.WithTraceID(ctx, d.trace)
	charge, err := w.create(ctx, d.id, d.cents)
	if err == nil {
		err = fault.Point(ctx, "worker.charge_created", d.id.String())
	}
	if err == nil {
		err = db.InTx(ctx, w.pool, func(tx pgx.Tx) error {
			// O aviso do pagamento pode ter chegado antes: só um pedido ainda sem cobrança muda aqui.
			_, err := tx.Exec(ctx, `UPDATE deposits SET status = 'awaiting_payment', provider_charge_id = $2, payment_url = $3,
				next_check_at = clock_timestamp() + $4::interval, updated_at = clock_timestamp() WHERE id = $1 AND status = 'requested'`,
				d.id, charge.Id, charge.PaymentUrl, w.fast)
			return err
		})
	}
	if err != nil {
		slog.WarnContext(ctx, "cobrança não criada; tentando de novo", "deposit_id", d.id, "error", telemetry.SafeText(err))
	}
	return true, nil
}

// checkCharge pergunta ao provedor por um depósito à espera de pagamento: o aviso pode nunca chegar.
func (w *worker) checkCharge(ctx context.Context) (found bool, err error) {
	d, err := w.due(ctx, "awaiting_payment")
	if err != nil {
		return false, ignoreNoRows(err)
	}
	ctx = telemetry.WithTraceID(ctx, d.trace)
	charge, err := w.find(ctx, d.id)
	if errors.Is(err, errUnknownCharge) {
		charge.Status, err = lost, nil
	}
	if err == nil {
		err = w.settle(ctx, notice{d.id, charge.Status, charge.AmountCents}, func(pgx.Tx) error { return nil })
	}
	if err != nil {
		slog.WarnContext(ctx, "cobrança não consultada; tentando de novo", "deposit_id", d.id, "error", telemetry.SafeText(err))
	}
	return true, nil
}

func ignoreNoRows(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	return err
}

// settle aplica ao depósito o que o provedor disse, pelo aviso ou pela consulta, e done, tudo em uma transação.
func (w *worker) settle(ctx context.Context, n notice, done func(pgx.Tx) error) error {
	var review bool
	err := db.InTx(ctx, w.pool, func(tx pgx.Tx) (err error) {
		if review, err = change(ctx, tx, n); err != nil {
			return err
		}
		if err := done(tx); err != nil {
			return err
		}
		return fault.Point(ctx, "worker.before_commit", n.reference.String())
	})
	if err == nil && review {
		slog.ErrorContext(ctx, "depósito em análise", "deposit_id", n.reference, "charge_status", string(n.status))
	}
	return err
}

// change é o único lugar que credita. O banco aceitaria 'credited' sem o movimento: os dois ficam aqui, juntos, e
// qualquer erro desfaz os dois.
func change(ctx context.Context, tx pgx.Tx, n notice) (review bool, err error) {
	var current, trace string
	var asked int64
	err = tx.QueryRow(ctx, "SELECT status, amount_cents, trace_id FROM deposits WHERE id = $1 FOR UPDATE", n.reference).Scan(&current, &asked, &trace)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, errUnknownDeposit
	}
	if err != nil {
		return false, err
	}
	switch current {
	case "credited", "under_review", "closed":
		return false, nil // nada que o provedor diga muda mais
	}

	next := string(n.status)
	var informed *int64
	switch n.status {
	case providerclient.ChargeStatusPending:
		return false, nil
	case providerclient.ChargeStatusPaid:
		next = "credited"
		if n.cents != asked {
			next, informed = "under_review", &n.cents
		}
	case providerclient.ChargeStatusDeclined, providerclient.ChargeStatusExpired, providerclient.ChargeStatusReturned, lost:
		if current == "declined" || current == "expired" {
			return false, nil
		}
		if n.status == providerclient.ChargeStatusReturned || n.status == lost {
			next = "under_review"
		}
	default:
		return false, errors.New("o provedor informou uma situação desconhecida")
	}
	if _, err := tx.Exec(ctx, "UPDATE deposits SET status = $2, provider_amount_cents = $3, updated_at = clock_timestamp() WHERE id = $1",
		n.reference, next, informed); err != nil {
		return false, err
	}
	if next == "credited" {
		if _, err := ledger.CreditDeposit(ctx, tx, n.reference, trace); err != nil {
			return false, fmt.Errorf("creditar: %w", err)
		}
	}
	return next == "under_review", nil
}
