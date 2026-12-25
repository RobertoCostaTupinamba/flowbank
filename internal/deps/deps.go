// Package deps fixa no go.mod as dependências aprovadas que ainda não têm uso, para que nenhuma frente
// precise alterá-lo. Apague a linha quando o código do produto importar o pacote.
package deps

import (
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	_ "github.com/nats-io/nats.go/jetstream"
	_ "go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	_ "go.opentelemetry.io/otel/metric"
	_ "modernc.org/sqlite"
)
