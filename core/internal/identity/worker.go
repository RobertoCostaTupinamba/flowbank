package identity

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"

	"flowbank/pkg/platform/db"
	"flowbank/pkg/platform/process"
	"flowbank/pkg/platform/telemetry"
)

const cleanInterval = time.Minute

// Loops são os trabalhos deste módulo no core-worker: a limpeza de sessões e contadores vencidos. É chamado uma vez, ao iniciar o
// processo. Um erro impede o início.
func Loops(pool *pgxpool.Pool, _ jetstream.JetStream) ([]process.Loop, error) {
	return []process.Loop{{Name: "a limpeza de sessões e contadores", Run: func(ctx context.Context) error {
		for {
			if err := clean(ctx, pool); err != nil && ctx.Err() == nil { // com o banco fora, tenta de novo na próxima
				slog.WarnContext(ctx, "a limpeza não terminou", "error", telemetry.SafeText(err))
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(cleanInterval):
			}
		}
	}}}, nil
}

// As condições são as de session.Authenticate, ao contrário, e um contador vencido há muito, qualquer que seja a regra.
const (
	expiredSession = `(expires_at < clock_timestamp() OR
		last_seen_at < clock_timestamp() - CASE audience WHEN 'admin' THEN interval '15 minutes' ELSE interval '30 minutes' END)`
	expiredCounter = `window_started_at < clock_timestamp() - interval '1 hour'`
)

// clean apaga o que venceu, uma linha por transação: com uma trava por vez, não há círculo com um login ou uma troca de
// senha. O DELETE repete a condição, porque a linha pode ter sido renovada depois da leitura.
func clean(ctx context.Context, pool *pgxpool.Pool) error {
	return errors.Join(
		cleanEach(ctx, pool, "SELECT ARRAY[encode(token_hash, 'hex')] FROM sessions WHERE "+expiredSession,
			"DELETE FROM sessions WHERE token_hash = decode($1, 'hex') AND "+expiredSession),
		cleanEach(ctx, pool, "SELECT ARRAY[audience, bucket] FROM auth_counters WHERE "+expiredCounter,
			"DELETE FROM auth_counters WHERE audience = $1 AND bucket = $2 AND "+expiredCounter))
}

// cleanEach passa a erase, uma a uma, as chaves que read devolve.
func cleanEach(ctx context.Context, pool *pgxpool.Pool, read, erase string) error {
	var keys [][]any
	if err := db.InTx(ctx, pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, read)
		if err != nil {
			return err
		}
		keys, err = pgx.CollectRows(rows, pgx.RowTo[[]any])
		return err
	}); err != nil {
		return err
	}
	for _, key := range keys {
		if err := db.InTx(ctx, pool, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, erase, key...)
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}
