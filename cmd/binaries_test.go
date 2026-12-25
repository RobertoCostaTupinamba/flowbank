package cmd_test

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"
)

// Um binário leva só o próprio serviço e nada que exista para testes.
func TestBinariesCarryOnlyTheirService(t *testing.T) {
	services := []string{"core", "provider", "audit", "risk"}
	for _, service := range services {
		out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", "flowbank/cmd/"+service).CombinedOutput() //nolint:gosec // argumentos do próprio teste
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		packages := strings.Fields(string(out))
		if len(packages) < 50 {
			t.Fatalf("%s: only %d packages", service, len(packages))
		}
		for _, p := range packages {
			if p == "testing" || strings.HasPrefix(p, "flowbank/internal/") || strings.HasPrefix(p, "flowbank/pkg/testkit") ||
				strings.HasSuffix(p, "sessiontest") || strings.Contains(p, "testcontainers") {
				t.Errorf("%s carries the test package %s", service, p)
			}
			for _, other := range services {
				if other != service && (p == "flowbank/"+other || strings.HasPrefix(p, "flowbank/"+other+"/")) {
					t.Errorf("%s carries %s", service, p)
				}
			}
		}
		if (service == "risk" || service == "provider") && bytes.Contains(out, []byte("jackc/pgx")) {
			t.Errorf("%s does not talk to PostgreSQL", service)
		}
		if service == "provider" && bytes.Contains(out, []byte("nats-io")) {
			t.Error("provider does not talk to the broker")
		}
	}
}

// O gate lê o que passa entre o navegador e as páginas: nada de terceiros nem dos serviços entra nele.
func TestGateUsesOnlyTheStandardLibrary(t *testing.T) {
	out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", "flowbank/cmd/gate").CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "flowbank/cmd/gate" {
		t.Errorf("gate carries %s", got)
	}
}
