// Package deps fixa no go.mod as dependências aprovadas que ainda não têm uso, para que nenhuma frente
// precise alterá-lo. Apague a linha quando o código do produto importar o pacote.
package deps

import (
	_ "github.com/exaring/otelpgx"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	_ "github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/nats-io/nats.go/jetstream"
	_ "go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	_ "go.opentelemetry.io/otel"
	_ "go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	_ "go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	_ "go.opentelemetry.io/otel/metric"
	_ "go.opentelemetry.io/otel/sdk/metric"
	_ "go.opentelemetry.io/otel/sdk/trace"
	_ "go.opentelemetry.io/otel/trace"
	_ "golang.org/x/crypto/argon2"
	_ "modernc.org/sqlite"
)
