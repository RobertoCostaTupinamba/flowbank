package coretest

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"flowbank/pkg/platform/tlsconf"
	"flowbank/pkg/testkit"
)

// As mesmas em toda a execução: dois core-api precisam aceitar o cookie um do outro.
var browserKeys = map[string][]byte{"browser_key_app": random(32), "browser_key_admin": random(32)}

// Keys junta a SECRETS_DIR as chaves que core-api e core-admin leem ao iniciar: mfa_key, que é MFAKey, browser_key_app
// e browser_key_admin. Quem chama server.New sem passar por Process precisa dela antes.
func Keys(t *testing.T) {
	t.Helper()
	testkit.AddSecrets(t, map[string][]byte{"mfa_key": MFAKey, "browser_key_app": browserKeys["browser_key_app"],
		"browser_key_admin": browserKeys["browser_key_admin"]})
}

// O que servicos.md dá a cada processo.
var secretsOf = map[string][]string{
	"api":    {"ca.crt", "db_core_api", "mfa_key", "browser_key_app"},
	"admin":  {"ca.crt", "db_core_admin", "mfa_key", "browser_key_admin"},
	"worker": {"ca.crt", "db_core_worker", "nkey_core-worker", "core-worker.crt", "core-worker.key", "core-worker-client.crt", "core-worker-client.key", "webhook.pub"},
}

// Core é um processo do core no ar. Kill, WaitExit, Restart e Output vêm de testkit.Process; o endereço não muda.
type Core struct {
	*testkit.Process
	Addr   string // "localhost:porta", como Provider.Send pede
	URL    string // "http://" + Addr, ou "https://" no worker
	Client *http.Client
}

// Process inicia "core api", "core admin" ou "core worker" com o banco de pg, só os segredos dele e endereços livres.
// Para dois iguais, chame duas vezes. Volta sem esperar: chame Ready, a não ser que ele deva cair antes.
//
// O worker precisa, antes, de testkit.NATS e de FakeProvider, que dão os segredos dele, e o endereço do provedor vai em
// env: "PROVIDER_URL="+provider.URL. env vale mais que o resto, menos
// em SECRETS_DIR.
//
// Com FAULT em env, mesmo vazia, a compilação é a que tem os pontos de parada. Só ela lê FAULT, também em Restart.
//
// Muda SECRETS_DIR, então não serve dentro de um teste paralelo. O Go não sabe que o teste depende do binário: depois de
// mudar um pacote que o teste não importa, rode com -count=1.
func Process(t *testing.T, pg *testkit.PG, command string, env ...string) *Core {
	t.Helper()
	names, ok := secretsOf[command]
	if !ok {
		t.Fatalf("coretest: processo %q desconhecido: use api, admin ou worker", command)
	}
	build := binary
	if slices.ContainsFunc(env, func(v string) bool { return strings.HasPrefix(v, "FAULT=") }) {
		build = faultBinary
	}
	path, err := build()
	if err != nil {
		t.Fatal(err)
	}
	pg.Secrets(t)
	Keys(t)

	c := &Core{Addr: freeAddr(t)}
	c.URL = "http://" + c.Addr
	transport := &http.Transport{DisableKeepAlives: true} // em uma conexão reusada, o net/http repetiria sozinho um pedido que caiu
	if command == "worker" {
		c.URL = "https://" + c.Addr
		if transport.TLSClientConfig, err = tlsconf.Client(""); err != nil {
			t.Fatal(err)
		}
		transport.TLSClientConfig.ServerName = "core-worker" // o nome de produção, que está no certificado
	}
	c.Client = &http.Client{Transport: transport, Timeout: 15 * time.Second} // mais que os 10 s do servidor
	env = append([]string{
		"CORE_DB_HOST=" + pg.Addr(), "HTTP_ADDR=" + c.Addr, "INTERNAL_ADDR=" + c.Addr, "WEB_DIR=", // cada processo só lê um dos dois endereços
	}, env...)
	c.Process = testkit.Start(t, path, []string{"core", command}, append(env, "SECRETS_DIR="+testkit.OnlySecrets(t, names...)))
	return c
}

// Ready espera o processo atender e alcançar o banco. Depois de Restart, chame de novo.
func (c *Core) Ready(t *testing.T) {
	t.Helper()
	c.WaitReady(t, func() bool {
		r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, c.URL+"/readyz", nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := c.Client.Do(r)
		if err != nil {
			return false
		}
		_ = res.Body.Close()
		return res.StatusCode == http.StatusOK
	})
}

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	_, port, err := net.SplitHostPort(l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return "localhost:" + port
}

// Uma compilação por pacote de teste, e só das que ele usar.
var (
	binary      = sync.OnceValues(func() (string, error) { return compile() })
	faultBinary = sync.OnceValues(func() (string, error) { return compile("-tags=faultinject") })
)

// O binário serve a vários testes, e nenhum pode apagá-lo. Quem apaga é um vigia, quando o fim do processo do teste
// fecha a outra ponta destes pipes, que por isso ficam guardados.
var binaryGuards []io.Closer

func compile(flags ...string) (string, error) {
	dir, err := os.MkdirTemp("", "coretest")
	if err != nil {
		return "", err
	}
	if err := removeAtExit(dir); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}

	path := filepath.Join(dir, "core")
	args := append([]string{"build", "-race", "-o", path}, flags...)
	if out, err := exec.CommandContext(context.Background(), "go", append(args, "flowbank/cmd/core")...).CombinedOutput(); err != nil { //nolint:gosec // argumentos fixos
		return "", fmt.Errorf("compilar cmd/core: %w\n%s", err, out)
	}
	return path, nil
}

func removeAtExit(dir string) error {
	guard := exec.Command("/bin/sh", "-c", `read line; rm -rf "$0"`, dir) //nolint:gosec,noctx // pasta de compile; termina com o pipe
	guard.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}               // o Ctrl+C do teste não o alcança
	alive, err := guard.StdinPipe()
	if err != nil {
		return err
	}
	if err := guard.Start(); err != nil { // já fecha as duas pontas do pipe
		return err
	}
	binaryGuards = append(binaryGuards, alive)
	return nil
}
