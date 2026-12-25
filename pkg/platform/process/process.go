// Package process dá aos programas dos quatro serviços o mesmo começo e o mesmo fim: endereços do ambiente, sinais,
// código de saída, servidores HTTP com prazos e encerramento sem cortar o que está em andamento.
package process

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"flowbank/pkg/platform/telemetry"
)

// releaseTimeout vale para cada recurso solto no fim: uma requisição presa não pode prender também a saída.
const releaseTimeout = time.Second

// Run executa uma tarefa que termina sozinha e devolve o código de saída: 0, ou 1 com o motivo no log. SIGTERM e
// SIGINT encerram o ctx de body; interrompida, a tarefa não terminou, e o erro dela vale.
func Run(ctx context.Context, service string, body func(context.Context) error) int {
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	flush, err := telemetry.Start(ctx, service)
	if err == nil {
		defer func() {
			limited, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseTimeout)
			defer cancel()
			if err := flush(limited); err != nil {
				slog.Warn("a telemetria não foi toda enviada", "error", err)
			}
		}()
		err = body(ctx)
	}
	if err != nil {
		slog.Error("terminou com erro", "error", err)
		return 1
	}
	return 0
}

// Daemon é Run para o que só termina quando pedem: depois de um sinal, a saída é 0, mesmo que ele chegue enquanto o
// processo ainda espera o banco.
func Daemon(ctx context.Context, service string, body func(context.Context) error) int {
	return Run(ctx, service, func(ctx context.Context) error {
		err := body(ctx)
		if ctx.Err() == nil {
			return err
		}
		slog.Info("encerrado a pedido", "interrupted", err)
		return nil
	})
}

// Close solta um recurso, como o conjunto de conexões, que espera todas voltarem, e desiste em 1 s.
func Close(what string, release func()) {
	if !within(releaseTimeout, release) {
		slog.Warn("não fechou a tempo", "resource", what)
	}
}

func within(limit time.Duration, f func()) bool {
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
		return true
	case <-time.After(limit):
		return false
	}
}

// ListenAddr lê de name onde escutar: "host:porta" ou ":porta".
func ListenAddr(name, fallback string) (string, error) {
	value := cmp.Or(os.Getenv(name), fallback)
	if _, port, err := net.SplitHostPort(value); err != nil || !validPort(port, 0) {
		return "", fmt.Errorf("%s=%q: use host:porta ou :porta, com a porta em número", name, value)
	}
	return value, nil
}

// HostAddr lê de name onde está um servidor: "nome" ou "nome:porta".
func HostAddr(name, fallback string) (string, error) {
	value := cmp.Or(os.Getenv(name), fallback)
	host, port, found := strings.Cut(value, ":")
	if host == "" || strings.ContainsAny(value, "/@ ") || found && !validPort(port, 1) {
		return "", fmt.Errorf("%s=%q: use nome ou nome:porta, com a porta em número", name, value)
	}
	return value, nil
}

func validPort(port string, lowest uint64) bool {
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n >= lowest
}

// WebhookDestination lê o destino que entra na assinatura dos webhooks, o mesmo no provider e no core-worker. O ponto
// separa os campos assinados, e por isso não pode aparecer nele.
func WebhookDestination() (string, error) {
	value, set := os.LookupEnv("WEBHOOK_DESTINATION")
	if !set {
		return "flowbank-local", nil
	}
	if value == "" || strings.Contains(value, ".") {
		return "", fmt.Errorf("WEBHOOK_DESTINATION=%q: use um nome sem ponto, igual no provider e no core-worker", value)
	}
	return value, nil
}
