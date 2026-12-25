package secrets

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRead(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SECRETS_DIR", dir)
	// Uma chave binária pode terminar em 0x0a: o conteúdo volta como está.
	const content = "\x00\xffbinary\n"
	if err := os.WriteFile(filepath.Join(dir, "mfa_key"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Read("mfa_key")
	if err != nil || string(got) != content {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestReadErrorNamesTheSecret(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SECRETS_DIR", dir)
	if err := os.WriteFile(filepath.Join(dir, "empty"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"absent", "empty"} {
		got, err := Read(name)
		if err == nil || got != nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: got %q, %v; want an error with the name", name, got, err)
		}
	}
}

// Nenhum nome pode sair da pasta de segredos.
func TestReadStaysInsideTheDirectory(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "secrets")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "outside"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SECRETS_DIR", dir)
	for _, name := range []string{"../outside", "", ".", filepath.Join(root, "outside")} {
		if got, err := Read(name); err == nil {
			t.Errorf("Read(%q) = %q, want an error", name, got)
		}
	}
}
