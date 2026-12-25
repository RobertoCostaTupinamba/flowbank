// Command secrets cria a pasta secrets/ com valores novos. É o que make secrets executa.
//
// Nunca imprime um segredo. Grava tudo em uma pasta temporária ao lado e só no fim a renomeia, para que uma
// interrupção não deixe secrets/ pela metade. Morto por SIGKILL, deixa a temporária, que o git ignora.
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/nats-io/nkeys"

	"flowbank/internal/pki"
)

const target = "secrets"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	if err := create(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "make secrets:", err)
		os.Exit(1)
	}
	fmt.Println("secrets/ criada, com valores novos. Não a envie nem a copie para o git.")
}

func create(ctx context.Context) (err error) {
	if _, err := os.Stat("go.mod"); err != nil { // em outra pasta, o git não ignoraria secrets/
		return errors.New("rode na raiz do projeto, onde está o go.mod; nada foi criado")
	}
	// O Rename do fim também recusa o que já existe; conferir antes dá uma mensagem clara e não gera nada à toa.
	if _, err := os.Lstat(target); err == nil {
		return errors.New("secrets/ já existe; nada foi alterado. Para trocar um segredo, siga docs/architecture/operacao.md")
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	temporary, err := os.MkdirTemp(".", ".secrets-")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(temporary))
		}
	}()
	w := &writer{ctx: ctx, dir: temporary}
	if err := generate(w); err != nil {
		return err
	}
	return os.Rename(temporary, target)
}

// writer grava os arquivos e para no primeiro erro ou sinal.
type writer struct {
	ctx context.Context
	dir string
}

func (w *writer) write(name string, content []byte) error {
	if w.ctx.Err() != nil {
		return errors.New("interrompido; secrets/ não foi criada")
	}
	return os.WriteFile(filepath.Join(w.dir, name), content, 0o600)
}

func (w *writer) pair(first string, a []byte, second string, b []byte) error {
	return errors.Join(w.write(first, a), w.write(second, b))
}

func generate(w *writer) error {
	// Cada superusuário é montado como /run/secrets/db_postgres no container do seu banco.
	for _, role := range []string{
		"postgres_core", "core_owner", "core_api", "core_admin", "core_worker", "core_auditor",
		"postgres_audit", "audit_owner", "audit_app",
	} {
		if err := w.write("db_"+role, []byte(rand.Text())); err != nil {
			return err
		}
	}
	for _, name := range []string{"mfa_key", "browser_key_app", "browser_key_admin"} {
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return err
		}
		if err := w.write(name, key); err != nil {
			return err
		}
	}
	for _, name := range []string{"webhook", "checkpoint"} {
		if err := signingKey(w, name); err != nil {
			return err
		}
	}
	if err := natsKeys(w); err != nil {
		return err
	}
	return certificates(w)
}

// signingKey grava um par Ed25519 em PEM: PKCS #8 a privada, PKIX a pública.
func signingKey(w *writer, name string) error {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	privateDER, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		return err
	}
	publicDER, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		return err
	}
	return w.pair(name+".key", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateDER}),
		name+".pub", pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicDER}))
}

// natsKeys grava um par por serviço e, em nats_nkeys.conf, as públicas como variáveis, que o nats.conf inclui: a
// imagem do NATS não tem shell para montá-las.
func natsKeys(w *writer) error {
	var variables strings.Builder
	for _, service := range []string{"core-worker", "audit", "risk", "nats-setup"} {
		user, err := nkeys.CreateUser()
		if err != nil {
			return err
		}
		seed, err := user.Seed()
		if err != nil {
			return err
		}
		public, err := user.PublicKey()
		if err != nil {
			return err
		}
		if err := w.pair("nkey_"+service, seed, "nkey_"+service+".pub", []byte(public)); err != nil {
			return err
		}
		fmt.Fprintf(&variables, "NKEY_%s: %s\n", strings.ToUpper(strings.ReplaceAll(service, "-", "_")), public)
	}
	return w.write("nats_nkeys.conf", []byte(variables.String()))
}

// certificates emite um certificado por servidor e um por cliente. A chave da autoridade fica em ca/, que
// nenhum container monta.
func certificates(w *writer) error {
	ca, err := pki.NewCA()
	if err != nil {
		return err
	}
	if err := os.Mkdir(filepath.Join(w.dir, "ca"), 0o700); err != nil {
		return err
	}
	if err := w.pair("ca.crt", ca.CertPEM, filepath.Join("ca", "ca.key"), ca.KeyPEM); err != nil {
		return err
	}
	for _, group := range []struct {
		issue func(name string) (cert, key []byte, err error)
		names []string
	}{
		{ca.Server, []string{"postgres-core", "postgres-audit", "nats", "provider", "core-worker"}},
		{ca.Client, []string{"core-worker-client", "audit-client"}},
	} {
		for _, name := range group.names {
			cert, key, err := group.issue(name)
			if err != nil {
				return err
			}
			if err := w.pair(name+".crt", cert, name+".key", key); err != nil {
				return err
			}
		}
	}
	return nil
}
