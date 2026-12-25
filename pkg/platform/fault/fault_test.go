package fault

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// O programa passa por um ponto e diz se saiu dele. Compilar de verdade é o que prova o que cada binário contém.
const program = `package main

import (
	"context"
	"fmt"
	"time"

	_ "flowbank/pkg/platform/db" // o que todo serviço carrega: a marca procurada não pode aparecer por acaso
	"flowbank/pkg/platform/fault"
	_ "flowbank/pkg/platform/telemetry"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer cancel()
	begin := time.Now()
	err := fault.Point(ctx, "api.locked", "key-1")
	fmt.Printf("err=%v waited=%v", err, time.Since(begin) > 500*time.Millisecond)
}
`

func build(t *testing.T, tags string) (binary string) {
	t.Helper()
	// Dentro do módulo, porque o pacote é dele; a pasta com _ não entra em ./...
	dir, err := os.MkdirTemp(".", "_program")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(program), 0o600); err != nil {
		t.Fatal(err)
	}
	binary = filepath.Join(t.TempDir(), "program")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-tags", tags, "-o", binary, "./"+dir).CombinedOutput(); err != nil { //nolint:gosec // argumentos do próprio teste
		t.Fatalf("%v\n%s", err, out)
	}
	return binary
}

func run(t *testing.T, binary, fault string) (output string, err error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary)
	cmd.Env = append(os.Environ(), "FAULT="+fault)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

const untouched = "err=<nil> waited=false"

func TestNormalBuildIgnoresFaults(t *testing.T) {
	binary := build(t, "")
	for _, fault := range []string{"api.locked:kill", "api.locked:pause", "api.locked:error", "nonsense"} {
		if out, err := run(t, binary, fault); err != nil || out != untouched {
			t.Errorf("FAULT=%s: %q, %v", fault, out, err)
		}
	}
	content, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	injected, err := os.ReadFile(build(t, "faultinject"))
	if err != nil {
		t.Fatal(err)
	}
	// A segunda busca mostra que a primeira encontraria o que procura.
	const marker = "<kill|pause|error>" // da mensagem de uso; FAULT aparece em qualquer binário, dentro de DEFAULT
	if bytes.Contains(content, []byte(marker)) {
		t.Error("the normal binary contains the fault code")
	}
	if !bytes.Contains(injected, []byte(marker)) {
		t.Error("the marker is not in the faultinject binary either")
	}
}

func TestFaultInject(t *testing.T) {
	binary := build(t, "faultinject")
	for _, tc := range []struct {
		fault string
		want  string // vazio: morto por SIGKILL
	}{
		{"", untouched},
		{"api.locked:kill", ""},
		{"api.locked:kill:key-1", ""},
		{"api.locked:kill:key-2", untouched},
		{"api.entries:kill", untouched},
		{"api.locked:error", "err=fault: api.locked waited=false"},
		{"api.locked:error:key-1", "err=fault: api.locked waited=false"},
		{"api.locked:error:key-2", untouched},
		{"api.locked:pause", "err=context deadline exceeded waited=true"},
		{"api.locked:pause:key-2", untouched},
	} {
		out, err := run(t, binary, tc.fault)
		if tc.want == "" {
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL || out != "" { //nolint:errcheck // o tipo é fixo no Unix
				t.Errorf("FAULT=%s: %q, %v; want SIGKILL", tc.fault, out, err)
			}
			continue
		}
		if err != nil || out != tc.want {
			t.Errorf("FAULT=%s: %q, %v; want %q", tc.fault, out, err, tc.want)
		}
	}
	// Um erro de digitação não pode passar por teste de queda que passou.
	for _, fault := range []string{"api.locked", "api.locked:explode", ":kill"} {
		if out, err := run(t, binary, fault); err == nil || !strings.Contains(out, "FAULT") {
			t.Errorf("FAULT=%s: %q, %v; want the process to refuse it", fault, out, err)
		}
	}
}
