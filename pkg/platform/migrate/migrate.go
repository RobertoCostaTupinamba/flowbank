// Package migrate aplica as migrações de um serviço ao banco dele no PostgreSQL.
package migrate

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database"
	"github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5/pgconn"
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
		return explain(m, err)
	}
	return ctx.Err()
}

const seeManual = "; veja docs/architecture/operacao.md#migração-interrompida"

// explain troca o texto do golang-migrate, que traz o arquivo inteiro e cita um comando que não existe aqui.
func explain(m *migrate.Migrate, err error) error {
	if dirty, ok := errors.AsType[migrate.ErrDirty](err); ok {
		return fmt.Errorf("a migração %d foi interrompida, e não se sabe se ela entrou; confira antes de rodar de novo"+seeManual, dirty.Version)
	}
	failure, ok := errors.AsType[database.Error](err)
	if !ok {
		return fmt.Errorf("aplicar as migrações: %w", err)
	}
	which := "uma migração" // com a conexão perdida, não dá para perguntar qual
	if version, _, err := m.Version(); err == nil {
		which = fmt.Sprintf("a migração %d", version)
	}
	reason := failure.OrigErr
	if pg, ok := errors.AsType[*pgconn.PgError](reason); ok {
		if pg.Position > 0 {
			which += fmt.Sprintf(", na linha %d,", failure.Line)
		}
		text := pg.Message
		if strings.HasPrefix(pg.Code, "22") { // o texto desta classe repete o valor recusado
			text = "valor recusado pelo banco"
		}
		reason = fmt.Errorf("%s (SQLSTATE %s)", text, pg.Code)
	}
	return fmt.Errorf("%s falhou: %w"+seeManual, which, reason)
}
