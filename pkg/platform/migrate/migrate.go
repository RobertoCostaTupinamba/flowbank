// Package migrate aplica as migrações de um serviço ao banco dele no PostgreSQL.
package migrate

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5/stdlib"

	"flowbank/pkg/platform/db"
	"flowbank/pkg/platform/process"
)

const limit = 5 * time.Minute // para cada migração e para esperar outra execução

// Up aplica, como c.Role, o que falta de files. Sem nada a aplicar, não faz nada. Duas execuções ao mesmo tempo passam
// uma por vez. Se ctx terminar, conclui a migração em andamento, para não deixá-la pela metade, e devolve o erro dele.
func Up(ctx context.Context, c db.Config, files fs.FS) error {
	c.MaxConns, c.StatementTimeout = 2, limit
	pool, err := db.Open(ctx, c)
	if err != nil {
		return err
	}
	defer process.Close("PostgreSQL", pool.Close)
	target, err := pgx.WithInstance(stdlib.OpenDBFromPool(pool), &pgx.Config{})
	if err != nil {
		return fmt.Errorf("preparar as migrações: %w", err)
	}
	defer func() { _ = target.Close() }()
	source, err := iofs.New(files, ".")
	if err != nil {
		return err
	}
	m, err := migrate.NewWithInstance("iofs", source, c.Database, target)
	if err != nil {
		return err
	}
	m.LockTimeout = limit
	defer context.AfterFunc(ctx, func() { m.GracefulStop <- true })()
	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("aplicar as migrações: %w", err)
	}
	return ctx.Err()
}
