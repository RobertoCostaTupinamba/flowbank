// Package core reúne os processos do serviço core. É o que cmd/core executa.
package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"

	adminserver "flowbank/core/internal/adminapi/server"
	"flowbank/core/internal/administration"
	appserver "flowbank/core/internal/appapi/server"
	"flowbank/core/internal/deposits"
	"flowbank/core/internal/identity"
	"flowbank/core/internal/identity/cli"
	"flowbank/core/internal/messaging"
	"flowbank/core/internal/notifications"
	"flowbank/core/internal/web"
	"flowbank/core/migrations"
	"flowbank/pkg/platform/bus"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/platform/migrate"
	"flowbank/pkg/platform/process"
	"flowbank/pkg/platform/tlsconf"
)

const usage = `uso: flowbank core <comando>

  api                    atende o cliente
  admin                  atende o administrador
  worker                 publica e lê eventos e recebe os avisos do provedor
  migrate                aplica as migrações do banco
  nats-setup             cria os fluxos e os leitores do NATS
  reset-reader <leitor>  faz o leitor receber tudo de novo; o serviço dele deve estar parado
  admin create           cria um administrador
  admin reset            troca o segundo fator de um administrador
  admin remove           remove um administrador
`

// Run executa o comando de args, que começa por "core", e devolve o código de saída: 2 se o comando não existir.
func Run(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer) int {
	command := func(words ...string) bool {
		if len(args) != len(words)+1 || args[0] != "core" {
			return false
		}
		for i, word := range words {
			if word != "" && args[i+1] != word {
				return false
			}
		}
		return true
	}
	switch {
	case command("api"):
		return process.Daemon(ctx, "core-api", func(ctx context.Context) error {
			return serveWeb(ctx, "app", ":18080", "core_api", 20, appserver.New)
		})
	case command("admin"):
		return process.Daemon(ctx, "core-admin", func(ctx context.Context) error {
			return serveWeb(ctx, "admin", ":18081", "core_admin", 10, adminserver.New)
		})
	case command("worker"):
		return process.Daemon(ctx, "core-worker", work)
	case command("migrate"):
		return process.Run(ctx, "core-migrate", func(ctx context.Context) error {
			c, err := database("core_owner")
			if err != nil {
				return err
			}
			return migrate.Up(ctx, c, migrations.FS)
		})
	case command("nats-setup"):
		return process.Run(ctx, "nats-setup", func(ctx context.Context) error { return setUpBroker(ctx, messaging.Setup) })
	case command("reset-reader", ""):
		return process.Run(ctx, "nats-setup", func(ctx context.Context) error {
			return setUpBroker(ctx, func(ctx context.Context, js jetstream.JetStream) error {
				return messaging.ResetReader(ctx, js, args[2])
			})
		})
	case command("admin", "create"):
		return manageAdmins(ctx, in, out, errOut, cli.CreateAdmin)
	case command("admin", "reset"):
		return manageAdmins(ctx, in, out, errOut, cli.ResetAdmin)
	case command("admin", "remove"):
		return manageAdmins(ctx, in, out, errOut, cli.RemoveAdmin)
	}
	_, _ = io.WriteString(errOut, usage)
	return 2
}

func database(role string) (db.Config, error) {
	host, err := process.HostAddr("CORE_DB_HOST", "postgres-core")
	return db.Config{Host: host, Database: "flowbank", Role: role}, err
}

func openPool(ctx context.Context, role string, conns int32) (*pgxpool.Pool, error) {
	c, err := database(role)
	if err != nil {
		return nil, err
	}
	c.MaxConns = conns
	return db.Open(ctx, c)
}

// serveWeb é o core-api ou o core-admin.
func serveWeb(ctx context.Context, audience, addr, role string, conns int32, routes func(*pgxpool.Pool) (http.Handler, error)) error {
	addr, err := process.ListenAddr("HTTP_ADDR", addr)
	if err != nil {
		return err
	}
	static, err := webFiles()
	if err != nil {
		return err
	}
	pool, err := openPool(ctx, role, conns)
	if err != nil {
		return err
	}
	defer process.Close("PostgreSQL", pool.Close)
	api, err := routes(pool)
	if err != nil {
		return err
	}
	return process.Serve(ctx, []process.Server{{Addr: addr, Handler: web.Handler(audience, api, static, pool)}})
}

// webFiles abre a pasta da aplicação. WEB_DIR vazia, e não ausente, desliga os arquivos: em desenvolvimento, quem os
// serve é o Vite.
func webFiles() (fs.FS, error) {
	dir, set := os.LookupEnv("WEB_DIR")
	if !set {
		dir = "/web"
	}
	if dir == "" {
		return nil, nil
	}
	root, err := os.OpenRoot(dir)
	if err == nil {
		_, err = root.Stat("index.html")
	}
	if err != nil {
		return nil, fmt.Errorf("WEB_DIR=%s não tem index.html, ou não pode ser lida: %w", process.Quote(dir), reason(err))
	}
	return root.FS(), nil
}

// reason tira do erro o caminho, que a mensagem já mostra ou omite.
func reason(err error) error {
	if p, ok := errors.AsType[*fs.PathError](err); ok {
		return p.Err
	}
	return err
}

// work é o core-worker. Não espera o NATS: sem ele, os eventos ficam no outbox.
func work(ctx context.Context) error {
	addr, err := process.ListenAddr("INTERNAL_ADDR", ":8443")
	if err != nil {
		return err
	}
	if _, err := process.WebhookDestination(); err != nil { // conferido já, antes de esperar o banco; quem o usa é deposits
		return err
	}
	tlsConfig, err := tlsconf.Server("core-worker")
	if err != nil {
		return err
	}
	nc, js, err := bus.Connect(ctx, "core-worker")
	if err != nil {
		return err
	}
	defer process.Close("NATS", nc.Close)
	pool, err := openPool(ctx, "core_worker", 8) // o publicador ocupa uma enquanto lidera
	if err != nil {
		return err
	}
	defer process.Close("PostgreSQL", pool.Close)

	publisher, feedback := messaging.Publisher{Pool: pool, JS: js}, messaging.Feedback{Pool: pool}
	loops := []process.Loop{
		{Name: "o publicador de eventos", Run: publisher.Run},
		{Name: "o leitor dos retornos", Run: func(ctx context.Context) error { return feedback.Run(ctx, js) }},
	}
	for _, module := range []func(*pgxpool.Pool, jetstream.JetStream) ([]process.Loop, error){
		deposits.Loops, notifications.Loops, identity.Loops, administration.Loops,
	} {
		more, err := module(pool, js)
		if err != nil {
			return err
		}
		loops = append(loops, more...)
	}
	webhook, err := deposits.WebhookHandler(pool)
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.Handle("GET /healthz", process.TimeLimit(http.HandlerFunc(web.Healthz)))
	mux.Handle("GET /readyz", process.TimeLimit(web.Readyz(pool)))
	mux.Handle("/", webhook)
	return process.Serve(ctx, []process.Server{{Addr: addr, TLS: tlsConfig, Handler: mux}}, loops...)
}

func setUpBroker(ctx context.Context, change func(context.Context, jetstream.JetStream) error) error {
	nc, js, err := bus.Connect(ctx, "nats-setup")
	if err != nil {
		return err
	}
	defer process.Close("NATS", nc.Close)
	if err := change(ctx, js); err != nil {
		return err
	}
	slog.InfoContext(ctx, "NATS pronto")
	return nil
}

// manageAdmins conversa com uma pessoa: o erro vai para a tela, e Ctrl+C encerra na hora, porque a leitura do terminal
// não obedece ao ctx.
func manageAdmins(ctx context.Context, in io.Reader, out, errOut io.Writer, command func(context.Context, io.Reader, io.Writer, *pgxpool.Pool) error) int {
	pool, err := openPool(ctx, "core_owner", 2)
	if err == nil {
		defer process.Close("PostgreSQL", pool.Close)
		err = command(ctx, in, out, pool)
	}
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "\nErro:", err)
		return 1
	}
	return 0
}
