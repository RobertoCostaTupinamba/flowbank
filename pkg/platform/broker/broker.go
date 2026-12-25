// Package broker abre o NATS para um processo: confere o endereço e, para quem precisa, espera por ele.
package broker

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"flowbank/pkg/platform/bus"
)

const waitTimeout = 30 * time.Second

// Connect é bus.Connect, que não espera o broker, mas recusa um NATS_URL que nunca funcionaria.
func Connect(ctx context.Context, service string) (*nats.Conn, jetstream.JetStream, error) {
	if value := os.Getenv("NATS_URL"); value != "" {
		if u, err := url.Parse(value); err != nil || u.Scheme != "tls" || u.Hostname() == "" {
			return nil, nil, fmt.Errorf("NATS_URL=%q: use tls://nome:porta", value)
		}
	}
	return bus.Connect(ctx, service)
}

// Wait espera a conexão por até 30 s.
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
