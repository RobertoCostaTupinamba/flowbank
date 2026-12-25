package deposits

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"

	"flowbank/pkg/platform/process"
)

// Loops são os trabalhos deste módulo no core-worker: a cobrança, os avisos recebidos e a consulta ao provedor. É chamado uma vez, ao iniciar o
// processo. Um erro impede o início.
func Loops(_ *pgxpool.Pool, _ jetstream.JetStream) ([]process.Loop, error) { return nil, nil }
