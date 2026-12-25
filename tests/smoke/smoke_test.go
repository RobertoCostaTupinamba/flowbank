// Package smoke_test confere, sem Docker, o que o smoke e o make secrets fazem quando algo dá errado.
package smoke_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fake põe na frente do PATH comandos falsos, cada um com o corpo dado.
func fake(t *testing.T, commands map[string]string) []string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range commands {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/bash\n"+body), 0o700); err != nil { //nolint:gosec // precisa ser executável
			t.Fatal(err)
		}
	}
	return append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
}

// Com o Docker travado, a limpeza desiste no prazo e diz o que não conseguiu.
func TestCleanupGivesUpWhenDockerHangs(t *testing.T) {
	const docker = `case "$*" in
"compose config"*) echo '"image": "postgres:x", "user": "501:501", "target":18080,"published":"1", "target":18081,"published":"1", "target":18090,"published":"1"' ;;
"compose build"*) touch "$0.hung"; exit 1 ;;
*) [[ ! -e $0.hung ]] || sleep 300 ;;
esac`
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "./smoke.sh")
	cmd.Env = append(fake(t, map[string]string{"docker": docker, "make": "exit 0"}), "SMOKE_PATIENCE=6")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("não terminou:\n%s", &out)
	}
	if exit := new(exec.ExitError); !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Errorf("saída: %v", err)
	}
	for _, want := range []string{"a limpeza passou de 6 s", "não deu para conferir o que sobrou", "make smoke: FALHOU"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("falta %q em:\n%s", want, &out)
		}
	}
}

func TestSecretsChecksTheUser(t *testing.T) {
	makefile, err := filepath.Abs("../../Makefile")
	if err != nil {
		t.Fatal(err)
	}
	env := fake(t, map[string]string{"go": "exit 0"})
	for line, ok := range map[string]bool{
		"": true, "FLOWBANK_UID=501": true, "FLOWBANK_UID=501\r": true, "APP_PORT=18082": true,
		"FLOWBANK_UID=": false, "FLOWBANK_UID=0": false, "FLOWBANK_UID=00": false, `FLOWBANK_UID="0"`: false, "FLOWBANK_UID='0'": false,
		"FLOWBANK_UID=0 # x": false, "FLOWBANK_UID=501\nFLOWBANK_UID=0": false, "FLOWBANK_UID=ana": false,
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(line), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), "make", "-f", makefile, "secrets") //nolint:gosec // argumentos do próprio teste
		cmd.Dir, cmd.Env = dir, env
		if out, err := cmd.CombinedOutput(); (err == nil) != ok {
			t.Errorf("%q: %v\n%s", line, err, out)
		}
	}
}
