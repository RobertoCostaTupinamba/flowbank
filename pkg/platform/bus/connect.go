// Package bus liga os serviços ao NATS JetStream.
package bus

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/nats-io/nkeys"

	"flowbank/pkg/platform/process"
	"flowbank/pkg/platform/secrets"
	"flowbank/pkg/platform/tlsconf"
)

const (
	defaultURL = "tls://nats:4222"
	// apiPrefix é o caminho até a conta BUS, que guarda os fluxos; está em deploy/nats/nats.conf.
	apiPrefix     = "BUS.API"
	reconnectWait = time.Second
	waitTimeout   = 30 * time.Second
	pingInterval  = 10 * time.Second // o padrão, 2 min, deixaria uma conexão muda por 6 min

	// maxFailures é quantas entregas podem falhar. A seguinte vai para as mensagens mortas.
	maxFailures = 8
)

// Connect entra em NATS_URL, ou em tls://nats:4222 sem ela, com a chave nkey_<service>. Não espera o broker: se
// ele não responder na primeira tentativa, devolve a conexão assim mesmo, que segue tentando para sempre e
// registra o motivo no log. Quem precisa dele para começar chama Wait. Enquanto está fora, publicar falha na
// hora. Só dão erro o ctx encerrado, um NATS_URL que nunca funcionaria e um segredo ausente ou inválido.
func Connect(ctx context.Context, service string) (*nats.Conn, jetstream.JetStream, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	address := cmp.Or(os.Getenv("NATS_URL"), defaultURL)
	if u, err := url.Parse(address); err != nil || u.Scheme != "tls" || u.Hostname() == "" || strings.ContainsAny(address, "@,") {
		// Sem o valor: o nats.go lê uma lista, e uma senha pode estar em qualquer parte dela.
		return nil, nil, errors.New("NATS_URL: use um endereço só, tls://nome:porta, sem usuário nem senha")
	}
	name := "nkey_" + service
	seed, err := secrets.Read(name)
	if err != nil {
		return nil, nil, err
	}
	key, err := nkeys.FromSeed(seed)
	if err != nil {
		return nil, nil, fmt.Errorf("segredo %q: %w", name, err)
	}
	public, err := key.PublicKey()
	if err != nil {
		return nil, nil, fmt.Errorf("segredo %q: %w", name, err)
	}
	tlsConfig, err := tlsconf.Client("") // o nats.go preenche ServerName com o nome em NATS_URL
	if err != nil {
		return nil, nil, err
	}
	reason := "" // a cada segundo, o mesmo motivo encheria o log; o nats.go chama um tratador por vez
	nc, err := nats.Connect(address,
		nats.Name(service),
		nats.Nkey(public, key.Sign),
		nats.Secure(tlsConfig),
		nats.IgnoreDiscoveredServers(), // o broker não escolhe onde o serviço entra
		nats.RetryOnFailedConnect(true),
		nats.IgnoreAuthErrorAbort(),
		nats.MaxReconnects(-1),
		nats.ReconnectWait(reconnectWait),
		nats.PingInterval(pingInterval), // com 2 respostas pendentes toleradas, uma conexão muda cai em até 40 s
		nats.ReconnectBufSize(-1),       // quem publica guarda o que falta e tenta de novo; guardar aqui repetiria
		nats.ConnectHandler(func(*nats.Conn) { slog.Info("conectado ao NATS") }),
		nats.ReconnectHandler(func(*nats.Conn) { reason = ""; slog.Info("conectado de novo ao NATS") }),
		nats.DisconnectErrHandler(func(_ *nats.Conn, err error) {
			if err != nil { // nil: foi o próprio processo que fechou
				slog.Warn("conexão com o NATS caiu", "error", err)
			}
		}),
		nats.ReconnectErrHandler(func(_ *nats.Conn, err error) {
			if err.Error() != reason {
				reason = err.Error()
				slog.Warn("sem conexão com o NATS; tentando de novo", "error", err)
			}
		}),
		nats.ErrorHandler(func(_ *nats.Conn, _ *nats.Subscription, err error) {
			slog.Error("o NATS recusou uma operação", "error", err)
		}))
	if err != nil {
		return nil, nil, err
	}
	js, err := jetstream.NewWithAPIPrefix(nc, apiPrefix)
	if err != nil {
		nc.Close()
		return nil, nil, err
	}
	return nc, js, nil
}

// Wait espera a conexão por até 30 s: o broker e quem precisa dele começam juntos.
func Wait(ctx context.Context, nc *nats.Conn) error {
	ctx, cancel := context.WithTimeout(ctx, waitTimeout)
	defer cancel()
	for !nc.IsConnected() {
		select {
		case <-time.After(100 * time.Millisecond):
		case <-ctx.Done():
			return fmt.Errorf("o NATS não respondeu: %w", ctx.Err())
		}
	}
	return nil
}

// RetryDelays são as esperas depois da 1ª à 7ª falha: RETRY_BASE, ou 2 s sem ela, e o dobro a cada vez.
func RetryDelays() ([]time.Duration, error) {
	base, err := time.ParseDuration(cmp.Or(os.Getenv("RETRY_BASE"), "2s"))
	if err != nil || base < time.Millisecond {
		return nil, fmt.Errorf("RETRY_BASE=%s: use uma duração de 1ms ou mais, como 2s", process.Quote(os.Getenv("RETRY_BASE")))
	}
	delays := make([]time.Duration, maxFailures-1)
	for i := range delays {
		delays[i] = base << i
	}
	return delays, nil
}
