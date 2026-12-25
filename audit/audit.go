// Package audit é a auditoria independente. É o que cmd/audit executa.
package audit

import (
	"context"
	"io"
	"log/slog"
	"slices"
	"time"

	"flowbank/audit/migrations"
	"flowbank/pkg/platform/broker"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/platform/migrate"
	"flowbank/pkg/platform/process"
)

const usage = `uso: flowbank audit <comando>

  migrate  aplica as migrações do banco
  serve    guarda e confere os eventos
`

// Run executa o comando de args, que começa por "audit", e devolve o código de saída: 2 se o comando não existir.
func Run(ctx context.Context, args []string, _ io.Reader, _, errOut io.Writer) int {
	switch {
	case slices.Equal(args, []string{"audit", "serve"}):
		return process.Daemon(ctx, "audit", serve)
	case slices.Equal(args, []string{"audit", "migrate"}):
		return process.Run(ctx, "audit-migrate", func(ctx context.Context) error {
			host, err := auditHost()
			if err != nil {
				return err
			}
			return migrate.Up(ctx, db.Config{Host: host, Database: "audit", Role: "audit_owner"}, migrations.FS)
		})
	}
	_, _ = io.WriteString(errOut, usage)
	return 2
}

func auditHost() (string, error) { return process.HostAddr("AUDIT_DB_HOST", "postgres-audit") }

// serve abre os dados e o broker e espera o fim. Ainda não lê nada.
func serve(ctx context.Context) error {
	host, err := auditHost()
	if err != nil {
		return err
	}
	coreHost, err := process.HostAddr("CORE_DB_HOST", "postgres-core")
	if err != nil {
		return err
	}
	nc, _, err := broker.Connect(ctx, "audit")
	if err != nil {
		return err
	}
	defer process.Close("NATS", nc.Close)
	// São 5 conexões no processo, somando os dois bancos.
	own, err := db.Open(ctx, db.Config{Host: host, Database: "audit", Role: "audit_app", MaxConns: 3})
	if err != nil {
		return err
	}
	defer process.Close("PostgreSQL da auditoria", own.Close)
	core, err := db.Open(ctx, db.Config{Host: coreHost, Database: "flowbank", Role: "core_auditor", MaxConns: 2, StatementTimeout: 5 * time.Minute})
	if err != nil {
		return err
	}
	defer process.Close("PostgreSQL do core", core.Close)
	if err := broker.Wait(ctx, nc); err != nil {
		return err
	}
	slog.InfoContext(ctx, "pronto")
	return process.Serve(ctx, nil)
}
