// Package provider é o provedor de pagamentos fictício. É o que cmd/provider executa.
package provider

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"slices"
	"time"

	"flowbank/pkg/platform/process"
	"flowbank/pkg/platform/sqlite"
	"flowbank/pkg/platform/tlsconf"
	"flowbank/provider/internal/api"
	"flowbank/provider/internal/charges"
	"flowbank/provider/internal/page"
	"flowbank/provider/schema"
)

const usage = `uso: flowbank provider <comando>

  serve                            atende a página de pagamento e, em outra porta, a API interna
  account fund <conta> <centavos>  repõe o saldo de uma conta fictícia: a, b ou c
  charge show <referência>         mostra a situação de uma cobrança
  charge return <referência>       devolve uma cobrança paga à conta que pagou
`

// Run executa o comando de args, que começa por "provider", e devolve o código de saída: 2 se o comando não existir ou
// um argumento não se ler, e 1 se ele falhar.
func Run(ctx context.Context, args []string, _ io.Reader, out, errOut io.Writer) int {
	if slices.Equal(args, []string{"provider", "serve"}) {
		return process.Daemon(ctx, "provider", serve)
	}
	if command := operator(args, out); command != nil {
		return operate(ctx, command, errOut)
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
	destination, err := process.WebhookDestination()
	if err != nil {
		return err
	}
	webhooks, err := webhookURL()
	if err != nil {
		return err
	}
	pageURL, err := process.ProviderPage()
	if err != nil {
		return err
	}
	ttl, err := process.Interval("CHARGE_TTL", 24*time.Hour)
	if err != nil {
		return err
	}
	base, err := process.Interval("RETRY_BASE", 2*time.Second)
	if err != nil {
		return err
	}
	tlsConfig, err := tlsconf.Server("provider", api.Worker, api.Audit)
	if err != nil {
		return err
	}
	keys, err := charges.Keys()
	if err != nil {
		return err
	}
	outgoing, err := tlsconf.Client("")
	if err != nil {
		return err
	}
	data, err := sqlite.Open(ctx, dataFile(), schema.SQL)
	if err != nil {
		return fmt.Errorf("DATA_FILE: %w", err)
	}
	defer process.Close("SQLite", func() { _ = data.Close() })
	// Uma conexão: os pedidos esperam a vez aqui, onde a espera obedece ao prazo deles, e não no arquivo.
	data.SetMaxOpenConns(1)
	store := charges.Store{DB: data}
	sender := charges.NewSender(store, webhooks, destination, keys, base, outgoing)
	return process.Serve(ctx, []process.Server{
		{Addr: public, Handler: process.TimeLimit(page.New(store))},
		{Addr: internal, TLS: tlsConfig, Handler: api.New(store, keys[0], pageURL, ttl)},
	}, process.Loop{Name: "webhooks", Run: sender.Run})
}

// webhookURL é para onde vão os avisos. Sem https, iriam abertos.
func webhookURL() (string, error) {
	value := cmp.Or(os.Getenv("WEBHOOK_URL"), "https://core-worker:8443/webhooks/provider")
	if u, err := url.Parse(value); err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return "", errors.New("WEBHOOK_URL: use um endereço https, sem usuário")
	}
	return value, nil
}
