// Package risk procura padrões suspeitos nos eventos. É o que cmd/risk executa.
package risk

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"

	"flowbank/pkg/platform/broker"
	"flowbank/pkg/platform/process"
	"flowbank/pkg/platform/sqlite"
	"flowbank/risk/schema"
)

const usage = `uso: flowbank risk <comando>

  serve  aplica as regras de suspeita aos eventos
`

// Run executa o comando de args, que começa por "risk", e devolve o código de saída: 2 se o comando não existir.
func Run(ctx context.Context, args []string, _ io.Reader, _, errOut io.Writer) int {
	if slices.Equal(args, []string{"risk", "serve"}) {
		return process.Daemon(ctx, "risk", serve)
	}
	_, _ = io.WriteString(errOut, usage)
	return 2
}

// serve abre os dados e o broker e espera o fim. Ainda não lê nada.
func serve(ctx context.Context) error {
	nc, _, err := broker.Connect(ctx, "risk")
	if err != nil {
		return err
	}
	defer process.Close("NATS", nc.Close)
	data, err := sqlite.Open(ctx, cmp.Or(os.Getenv("DATA_FILE"), "/data/risk.db"), schema.SQL)
	if err != nil {
		return fmt.Errorf("DATA_FILE: %w", err)
	}
	defer process.Close("SQLite", func() { _ = data.Close() })
	if err := broker.Wait(ctx, nc); err != nil {
		return err
	}
	slog.InfoContext(ctx, "pronto")
	return process.Serve(ctx, nil)
}
