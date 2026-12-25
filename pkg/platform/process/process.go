// Package process dá aos programas dos quatro serviços o mesmo começo e o mesmo fim: endereços do ambiente, sinais,
// código de saída, servidores HTTP com prazos e encerramento sem cortar o que está em andamento.
package process

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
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
	context.AfterFunc(ctx, stop) // o segundo sinal volta ao padrão e encerra na hora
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
		slog.Error("terminou com erro", "error", telemetry.SafeText(err))
		return 1
	}
	return 0
}

// Daemon é Run para o que só termina quando pedem: depois de um sinal, a saída é 0, mesmo que ele chegue enquanto o
// processo ainda espera o banco. O que quebrou em Serve antes do sinal continua sendo erro.
func Daemon(ctx context.Context, service string, body func(context.Context) error) int {
	return Run(ctx, service, func(ctx context.Context) error {
		err := body(ctx)
		var b broken
		if ctx.Err() == nil || errors.As(err, &b) {
			return err
		}
		slog.Info("encerrado a pedido", "interrupted", telemetry.SafeText(err))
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

// Quote põe entre aspas o valor de uma variável, para uma mensagem de erro. Com "@", pode ser um endereço com senha, e
// não aparece.
func Quote(value string) string {
	if strings.Contains(value, "@") {
		return `"(omitido: tem @)"`
	}
	return strconv.Quote(value)
}

// ListenAddr lê de name onde escutar: "host:porta" ou ":porta".
func ListenAddr(name, fallback string) (string, error) {
	value := cmp.Or(os.Getenv(name), fallback)
	if _, port, err := net.SplitHostPort(value); err != nil || strings.Contains(value, "@") || !validPort(port, 0) {
		return "", fmt.Errorf("%s=%s: use host:porta ou :porta, com a porta em número", name, Quote(value))
	}
	return value, nil
}

// HostAddr lê de name onde está um servidor: "nome" ou "nome:porta".
func HostAddr(name, fallback string) (string, error) {
	value := cmp.Or(os.Getenv(name), fallback)
	host, port, found := strings.Cut(value, ":")
	if host == "" || strings.ContainsAny(value, "/@ ") || found && !validPort(port, 1) {
		return "", fmt.Errorf("%s=%s: use nome ou nome:porta, com a porta em número", name, Quote(value))
	}
	return value, nil
}

func validPort(port string, lowest uint64) bool {
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n >= lowest
}

func validIPv6(host string) bool {
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.Is6()
}

// WebhookDestination lê o destino que entra na assinatura dos webhooks, o mesmo no provider e no core-worker. O ponto
// separa os campos assinados, e por isso não pode aparecer nele.
func WebhookDestination() (string, error) {
	value, set := os.LookupEnv("WEBHOOK_DESTINATION")
	if !set {
		return "flowbank-local", nil
	}
	if value == "" || strings.Contains(value, ".") {
		return "", fmt.Errorf("WEBHOOK_DESTINATION=%s: use um nome sem ponto, igual no provider e no core-worker", Quote(value))
	}
	return value, nil
}

// Interval lê uma duração de name. Um erro impede o início: com um valor que não se lê, ou perto de zero, um laço não
// pararia nunca.
func Interval(name string, fallback time.Duration) (time.Duration, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(value)
	if err != nil || d < time.Millisecond {
		return 0, fmt.Errorf("%s=%s: use uma duração de 1ms ou mais, como 2s", name, Quote(value))
	}
	return d, nil
}

// ProviderPage lê onde a pessoa abre a página de pagamento, o mesmo no provider, que monta o endereço, e no
// core-worker, que só aceita endereços que comecem por ele. É só esquema, nome e porta, sem barra no fim. O erro não
// repete o valor: um link de pagamento copiado inteiro leva o token.
func ProviderPage() (string, error) {
	value := cmp.Or(os.Getenv("PROVIDER_PAGE_URL"), "http://provider.localhost:18090")
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" ||
		value != u.Scheme+"://"+u.Host || // sobrou caminho, consulta, fragmento ou usuário
		strings.HasSuffix(u.Host, ":") || u.Port() != "" && !validPort(u.Port(), 1) ||
		strings.ContainsAny(u.Host, "[]") && !validIPv6(u.Hostname()) {
		return "", errors.New("PROVIDER_PAGE_URL: use só http ou https, nome e porta, sem barra no fim, como http://provider.localhost:18090")
	}
	return value, nil
}
