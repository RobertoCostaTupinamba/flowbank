package administration

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"

	"flowbank/pkg/platform/process"
	"flowbank/pkg/platform/telemetry"
)

const expireInterval = time.Minute

// Loops são os trabalhos deste módulo no core-worker: o vencimento de atos. É chamado uma vez, ao iniciar o processo. Um
// erro impede o início.
func Loops(pool *pgxpool.Pool, _ jetstream.JetStream) ([]process.Loop, error) {
	return []process.Loop{{Name: "o vencimento de atos", Run: func(ctx context.Context) error {
		for {
			if err := expireActions(ctx, pool); err != nil && ctx.Err() == nil { // com o banco fora, tenta de novo na próxima
				slog.WarnContext(ctx, "o vencimento de atos não terminou", "error", telemetry.SafeText(err))
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(expireInterval):
			}
		}
	}}}, nil
}

// expireActions vence, um por transação, os pedidos que ninguém decidiu em 24 horas: com uma trava por vez, não há
// círculo com quem está decidindo.
func expireActions(ctx context.Context, pool *pgxpool.Pool) error {
	for {
		tag, err := pool.Exec(ctx, `UPDATE admin_actions SET status = 'expired', decided_at = clock_timestamp()
			 WHERE id = (SELECT id FROM admin_actions
			              WHERE status = 'pending' AND requested_at < clock_timestamp() - interval '24 hours'
			              ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED)`)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
	}
}
