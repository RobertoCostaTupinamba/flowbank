package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nats-io/nkeys"

	"flowbank/pkg/platform/tlsconf"
)

var expected = []string{
	"db_postgres_core", "db_core_owner", "db_core_api", "db_core_admin", "db_core_worker", "db_core_auditor",
	"db_postgres_audit", "db_audit_owner", "db_audit_app",
	"mfa_key", "browser_key_app", "browser_key_admin",
	"webhook.key", "webhook.pub", "checkpoint.key", "checkpoint.pub",
	"nkey_core-worker", "nkey_core-worker.pub", "nkey_audit", "nkey_audit.pub",
	"nkey_risk", "nkey_risk.pub", "nkey_nats-setup", "nkey_nats-setup.pub", "nats_nkeys.conf",
	"ca.crt", "ca/ca.key",
	"postgres-core.crt", "postgres-core.key", "postgres-audit.crt", "postgres-audit.key",
	"nats.crt", "nats.key", "provider.crt", "provider.key", "core-worker.crt", "core-worker.key",
	"core-worker-client.crt", "core-worker-client.key", "audit-client.crt", "audit-client.key",
}

// project devolve uma pasta que passa pela raiz do projeto.
func project(t *testing.T) (dir string) {
	t.Helper()
	dir = t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module flowbank\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func build(t *testing.T) (binary string) {
	t.Helper()
	binary = filepath.Join(t.TempDir(), "secrets")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", binary, ".").CombinedOutput(); err != nil { //nolint:gosec // argumentos do próprio teste
		t.Fatalf("%v\n%s", err, out)
	}
	return binary
}

func command(t *testing.T, binary, dir string) *exec.Cmd {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), binary)
	cmd.Dir = dir
	return cmd
}

// tree lê todos os arquivos abaixo de dir, com as permissões.
func tree(t *testing.T, dir string) (content map[string][]byte, modes map[string]fs.FileMode) {
	t.Helper()
	content, modes = map[string][]byte{}, map[string]fs.FileMode{}
	root := os.DirFS(dir)
	err := fs.WalkDir(root, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		modes[name] = info.Mode()
		if !d.IsDir() {
			content[name], err = fs.ReadFile(root, name)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return content, modes
}

func block(t *testing.T, content []byte) []byte {
	t.Helper()
	b, rest := pem.Decode(content)
	if b == nil || len(rest) != 0 {
		t.Fatal("not a single PEM block")
	}
	return b.Bytes
}

func TestSecrets(t *testing.T) {
	binary, dir := build(t), project(t)
	out, err := command(t, binary, dir).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	secrets := filepath.Join(dir, "secrets")
	files, modes := tree(t, secrets)

	t.Run("exactly the expected files", func(t *testing.T) {
		want := slices.Clone(expected)
		var got []string
		for name := range files {
			got = append(got, name)
		}
		slices.Sort(want)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Fatalf("got  %v\nwant %v", got, want)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
			t.Errorf("left something besides secrets/: %v, %v", entries, err)
		}
	})

	t.Run("permissions", func(t *testing.T) {
		for name, mode := range modes {
			want := fs.FileMode(0o600)
			if mode.IsDir() {
				want = fs.ModeDir | 0o700
			}
			if mode != want {
				t.Errorf("%s is %v, want %v", name, mode, want)
			}
		}
	})

	t.Run("nothing secret on the terminal", func(t *testing.T) {
		for name, content := range files {
			if text := strings.TrimSpace(string(content)); bytes.Contains(out, []byte(text)) {
				t.Errorf("the output has the content of %s", name)
			}
		}
	})

	t.Run("random values", func(t *testing.T) {
		seen := map[string]string{}
		for name, content := range files {
			if other, ok := seen[string(content)]; ok {
				t.Errorf("%s and %s are equal", name, other)
			}
			seen[string(content)] = name
			// 128 bits ou mais, em texto que o psql e o entrypoint da imagem leem sem alterar.
			if strings.HasPrefix(name, "db_") && (len(content) < 26 || strings.Trim(string(content), "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "") {
				t.Errorf("%s is short or has unexpected characters", name)
			}
		}
		for _, name := range []string{"mfa_key", "browser_key_app", "browser_key_admin"} {
			if len(files[name]) != 32 {
				t.Errorf("%s has %d bytes, want 32", name, len(files[name]))
			}
		}
	})

	t.Run("signing keys", func(t *testing.T) {
		for _, name := range []string{"webhook", "checkpoint"} {
			private, err := x509.ParsePKCS8PrivateKey(block(t, files[name+".key"]))
			if err != nil {
				t.Fatal(err)
			}
			public, err := x509.ParsePKIXPublicKey(block(t, files[name+".pub"]))
			if err != nil {
				t.Fatal(err)
			}
			key, ok := private.(ed25519.PrivateKey)
			if !ok || !key.Public().(ed25519.PublicKey).Equal(public) { //nolint:errcheck // o tipo é garantido pelo ed25519
				t.Errorf("%s.key and %s.pub are not an Ed25519 pair", name, name)
			}
		}
	})

	t.Run("NATS keys", func(t *testing.T) {
		for _, name := range []string{"core-worker", "audit", "risk", "nats-setup"} {
			pair, err := nkeys.FromSeed(files["nkey_"+name])
			if err != nil {
				t.Fatal(err)
			}
			public, err := pair.PublicKey()
			if err != nil || public != string(files["nkey_"+name+".pub"]) || !nkeys.IsValidPublicUserKey(public) {
				t.Errorf("nkey_%s.pub is not the user key of its seed, %v", name, err)
			}
			// O nats.conf usa estas variáveis; que ele as aceita, quem prova são os testes com o NATS.
			line := "NKEY_" + strings.ToUpper(strings.ReplaceAll(name, "-", "_")) + ": " + public + "\n"
			if !strings.Contains(string(files["nats_nkeys.conf"]), line) {
				t.Errorf("nats_nkeys.conf does not have %q", line)
			}
			if bytes.Contains(files["nats_nkeys.conf"], files["nkey_"+name]) {
				t.Errorf("nats_nkeys.conf has the seed of %s", name)
			}
		}
	})

	t.Run("certificates", func(t *testing.T) {
		t.Setenv("SECRETS_DIR", secrets)
		for _, name := range []string{"postgres-core", "postgres-audit", "nats", "provider", "core-worker"} {
			server, err := tlsconf.Server(name)
			if err != nil {
				t.Fatal(err)
			}
			client, err := tlsconf.Client("")
			if err != nil {
				t.Fatal(err)
			}
			leaf := server.Certificates[0].Leaf
			if _, err := leaf.Verify(x509.VerifyOptions{Roots: client.RootCAs, DNSName: name}); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
		server, err := tlsconf.Server("provider", "core-worker-client", "audit-client")
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"core-worker-client", "audit-client"} {
			client, err := tlsconf.Client(name)
			if err != nil {
				t.Fatal(err)
			}
			leaf := client.Certificates[0].Leaf
			if _, err := leaf.Verify(x509.VerifyOptions{Roots: server.ClientCAs, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
				t.Errorf("%s: %v", name, err)
			}
			if err := server.VerifyConnection(tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}}); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
		key, err := x509.ParsePKCS8PrivateKey(block(t, files["ca/ca.key"]))
		if err != nil {
			t.Fatal(err)
		}
		ca, err := x509.ParseCertificate(block(t, files["ca.crt"]))
		if err != nil {
			t.Fatal(err)
		}
		if k, ok := key.(*ecdsa.PrivateKey); !ok || !k.PublicKey.Equal(ca.PublicKey) {
			t.Error("ca/ca.key is not the key of ca.crt")
		}
	})

	t.Run("second run changes nothing", func(t *testing.T) {
		out, err := command(t, binary, dir).CombinedOutput()
		if err == nil || !strings.Contains(string(out), "secrets") {
			t.Errorf("%v, %q; want a refusal that names the directory", err, out)
		}
		after, modesAfter := tree(t, secrets)
		if len(after) != len(files) || len(modesAfter) != len(modes) {
			t.Error("the number of files changed")
		}
		for name, content := range files {
			if !bytes.Equal(after[name], content) {
				t.Errorf("%s changed", name)
			}
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
			t.Errorf("left something behind: %v, %v", entries, err)
		}
	})
}

// Qualquer coisa com o nome secrets é de alguém: nem uma pasta vazia, que o rename trocaria sem reclamar, é tocada.
func TestExistingPathIsRefused(t *testing.T) {
	binary := build(t)
	for name, create := range map[string]func(path string) error{
		"empty directory": func(p string) error { return os.Mkdir(p, 0o755) }, //nolint:gosec // a permissão tem de continuar esta
		"file":            func(p string) error { return os.WriteFile(p, []byte("mine"), 0o600) },
		"broken link":     func(p string) error { return os.Symlink("nowhere", p) },
	} {
		dir := project(t)
		path := filepath.Join(dir, "secrets")
		if err := create(path); err != nil {
			t.Fatal(err)
		}
		before, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if out, err := command(t, binary, dir).CombinedOutput(); err == nil {
			t.Errorf("%s: ran over it: %s", name, out)
		}
		after, err := os.Lstat(path)
		if err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() {
			t.Errorf("%s: changed: %v", name, err)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
			t.Errorf("%s: left something behind: %v, %v", name, entries, err)
		}
	}
}

// Fora da raiz, a pasta nasceria onde o git não a ignora.
func TestOnlyRunsAtTheProjectRoot(t *testing.T) {
	dir := t.TempDir()
	if out, err := command(t, build(t), dir).CombinedOutput(); err == nil || !strings.Contains(string(out), "raiz") {
		t.Errorf("%v, %q; want a refusal that mentions the root", err, out)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Errorf("left something: %v, %v", entries, err)
	}
}

func TestInterrupted(t *testing.T) {
	binary := build(t)
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGKILL} {
		t.Run(sig.String(), func(t *testing.T) {
			// O programa é rápido: repete até o sinal chegar com alguns arquivos já gravados.
			for range 200 {
				if interrupt(t, binary, sig) {
					return
				}
			}
			t.Fatal("never interrupted in the middle")
		})
	}
}

// interrupt manda o sinal assim que surge o primeiro arquivo e diz se ele chegou antes do fim.
func interrupt(t *testing.T, binary string, sig syscall.Signal) bool {
	t.Helper()
	dir := project(t)
	cmd := command(t, binary, dir)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(30 * time.Second); ; {
		if time.Now().After(deadline) {
			_ = cmd.Wait()
			t.Fatal("no file after 30 s")
		}
		if started, _ := filepath.Glob(filepath.Join(dir, ".secrets-*", "*")); len(started) > 0 {
			break
		}
		if _, err := os.Lstat(filepath.Join(dir, "secrets")); err == nil {
			break
		}
	}
	_ = cmd.Process.Signal(sig)
	if cmd.Wait() == nil {
		return false
	}
	if _, err := os.Lstat(filepath.Join(dir, "secrets")); err == nil {
		// Entre o Rename e a saída, a pasta já está pronta: o sinal chegou tarde.
		if files, _ := tree(t, filepath.Join(dir, "secrets")); len(files) != len(expected) {
			t.Errorf("%v left secrets/ with %d files, want %d", sig, len(files), len(expected))
		}
		return false
	}
	if left, err := os.ReadDir(dir); sig != syscall.SIGKILL && (err != nil || len(left) != 1) {
		t.Errorf("%v left %v, %v", sig, left, err)
	}
	return true
}
