// Package provider é o provedor de pagamentos fictício. É o que cmd/provider executa.
package provider

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"

	"flowbank/pkg/platform/process"
	"flowbank/pkg/platform/sqlite"
	"flowbank/pkg/platform/tlsconf"
	"flowbank/provider/internal/api"
	"flowbank/provider/schema"
)

const usage = `uso: flowbank provider <comando>

  serve  atende a página de pagamento e, em outra porta, a API interna
`

// Run executa o comando de args, que começa por "provider", e devolve o código de saída: 2 se o comando não existir.
func Run(ctx context.Context, args []string, _ io.Reader, _, errOut io.Writer) int {
	if slices.Equal(args, []string{"provider", "serve"}) {
		return process.Daemon(ctx, "provider", serve)
	}
	_, _ = io.WriteString(errOut, usage)
	return 2
}

func serve(ctx context.Context) error {
	public, err := process.ListenAddr("HTTP_ADDR", ":18090")
	if err != nil {
		return err
	}
	internal, err := process.ListenAddr("INTERNAL_ADDR", ":8443")
	if err != nil {
		return err
	}
	if _, err := process.WebhookDestination(); err != nil { // conferido já; quem o usa ainda não existe
		return err
	}
	tlsConfig, err := tlsconf.Server("provider", api.Worker, api.Audit)
	if err != nil {
		return err
	}
	data, err := sqlite.Open(ctx, cmp.Or(os.Getenv("DATA_FILE"), "/data/provider.db"), schema.SQL)
	if err != nil {
		return fmt.Errorf("DATA_FILE: %w", err)
	}
	defer process.Close("SQLite", func() { _ = data.Close() })
	return process.Serve(ctx, []process.Server{
		{Addr: public, Handler: process.TimeLimit(page())},
		{Addr: internal, TLS: tlsConfig, Handler: api.New()},
	})
}

func page() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "Provedor fictício do FlowBank. A página de pagamento ainda não está disponível.\n")
	})
	return mux
}
