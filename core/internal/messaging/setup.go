// Package messaging publica os eventos do core e lê o que os outros serviços devolvem.
package messaging

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"flowbank/pkg/platform/bus"
)

const brokerTimeout = 30 * time.Second

// Sem prazo nem limite, e ninguém apaga mensagem: auditoria e risco releem o passado.
var streams = []jetstream.StreamConfig{
	{Name: "CORE", Subjects: []string{"core.>"}, DenyDelete: true, DenyPurge: true, Duplicates: 2 * time.Minute},
	{Name: "FEEDBACK", Subjects: []string{"risk.>", "audit.>"}, DenyDelete: true, DenyPurge: true, Duplicates: 2 * time.Minute},
}

var readers = []struct {
	stream, name string
	atOnce       int // entregas sem confirmação ao mesmo tempo; com 1, o seguinte espera e a ordem se mantém
}{
	{"CORE", "audit", 1},
	{"CORE", "risk", 64},
	{"CORE", "notifications", 64},
	{"FEEDBACK", "core", 64},
}

// Setup cria os fluxos e os leitores; repetir não muda nada, a não ser as esperas, se RETRY_BASE mudou. Um fluxo
// que já exista com outra configuração dá erro. js é a conexão de nats-setup, a única que pode fazer isto.
func Setup(ctx context.Context, js jetstream.JetStream) error {
	if err := waitForBroker(ctx, js); err != nil {
		return err
	}
	for _, config := range streams {
		if _, err := js.CreateStream(ctx, config); err != nil {
			return fmt.Errorf("criar o fluxo %s: %w", config.Name, err)
		}
	}
	for _, r := range readers {
		if err := createReader(ctx, js, r.stream, r.name, r.atOnce); err != nil {
			return err
		}
	}
	return nil
}

// ResetReader apaga e recria o leitor, que recebe tudo de novo desde o primeiro evento. O serviço dele deve
// estar parado.
func ResetReader(ctx context.Context, js jetstream.JetStream, reader string) error {
	for _, r := range readers {
		if r.name != reader {
			continue
		}
		if _, err := bus.RetryDelays(); err != nil { // antes de apagar: sem ela, o leitor não voltaria
			return err
		}
		if err := waitForBroker(ctx, js); err != nil {
			return err
		}
		if err := js.DeleteConsumer(ctx, r.stream, r.name); err != nil && !errors.Is(err, jetstream.ErrConsumerNotFound) {
			return fmt.Errorf("apagar o leitor %s: %w", r.name, err)
		}
		return createReader(ctx, js, r.stream, r.name, r.atOnce)
	}
	return fmt.Errorf("não existe o leitor %q", reader)
}

func createReader(ctx context.Context, js jetstream.JetStream, stream, name string, atOnce int) error {
	delays, err := bus.RetryDelays()
	if err != nil {
		return err
	}
	_, err = js.CreateOrUpdateConsumer(ctx, stream, jetstream.ConsumerConfig{
		Durable:       name,
		AckPolicy:     jetstream.AckExplicitPolicy,
		MaxAckPending: atOnce,
		BackOff:       delays, // vale para erro e para queda: o que não foi confirmado volta depois da espera
		MaxDeliver:    -1,     // quem desiste é bus.Read, que antes guarda a mensagem
	})
	if err != nil {
		return fmt.Errorf("criar o leitor %s: %w", name, err)
	}
	return nil
}

// waitForBroker dá ao NATS 30 s para subir; os dois começam juntos.
func waitForBroker(ctx context.Context, js jetstream.JetStream) error {
	ctx, cancel := context.WithTimeout(ctx, brokerTimeout)
	defer cancel()
	for !js.Conn().IsConnected() {
		if !sleep(ctx, 100*time.Millisecond) {
			return fmt.Errorf("o NATS não respondeu: %w", ctx.Err())
		}
	}
	return nil
}

// sleep espera d e devolve false se ctx terminar antes.
func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-time.After(d):
		return true
	case <-ctx.Done():
		return false
	}
}
