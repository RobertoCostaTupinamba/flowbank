package cmd_test

import (
	"os"
	"strings"
	"testing"
)

// As versões de docs/architecture/tecnologias.md. go get e go mod tidy podem trocá-las sem avisar.
func TestApprovedVersions(t *testing.T) {
	mod, err := os.ReadFile("../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"go 1.27.5",
		"github.com/exaring/otelpgx v0.14.0",
		"github.com/golang-migrate/migrate/v4 v4.20.1",
		"github.com/google/uuid v1.6.0",
		"github.com/jackc/pgx/v5 v5.13.0",
		"github.com/nats-io/nats.go v1.56.0",
		"github.com/oapi-codegen/oapi-codegen/v2 v2.9.0",
		"github.com/oapi-codegen/runtime v1.10.0",
		"github.com/testcontainers/testcontainers-go v0.45.0",
		"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp v0.73.0",
		"go.opentelemetry.io/otel v1.48.0",
		"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp v1.48.0",
		"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp v1.48.0",
		"go.opentelemetry.io/otel/metric v1.48.0",
		"go.opentelemetry.io/otel/sdk v1.48.0",
		"go.opentelemetry.io/otel/sdk/metric v1.48.0",
		"go.opentelemetry.io/otel/trace v1.48.0",
		"golang.org/x/crypto v0.62.0",
		"modernc.org/sqlite v1.64.0",
	} {
		if !strings.Contains(string(mod), want+"\n") && !strings.Contains(string(mod), want+" // indirect\n") {
			t.Errorf("go.mod does not pin %s", want)
		}
	}
}
