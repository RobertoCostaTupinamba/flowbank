package coretest_test

import (
	"bytes"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"flowbank/core/internal/coretest"
	"flowbank/core/internal/session"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/platform/secrets"
	"flowbank/pkg/testkit"
)

func TestKeys(t *testing.T) {
	coretest.Keys(t)
	got := map[string][]byte{}
	for _, name := range []string{"mfa_key", "browser_key_app", "browser_key_admin"} {
		key, err := secrets.Read(name)
		must(t, err)
		if len(key) != 32 {
			t.Errorf("%s has %d bytes, want 32", name, len(key))
		}
		got[name] = key
	}
	if !bytes.Equal(got["mfa_key"], coretest.MFAKey) || bytes.Equal(got["browser_key_app"], got["browser_key_admin"]) {
		t.Error("want the MFAKey of the people, and one browser key for each audience")
	}
}

func TestTwoAPIs(t *testing.T) {
	pg := testkit.Postgres(t, "core")
	ana := coretest.Customer(t, pg)
	var token string
	must(t, db.InTx(t.Context(), pg.Pool(t, db.Config{Role: "core_api"}), func(tx pgx.Tx) (err error) {
		token, err = session.Create(t.Context(), tx, ana.ID, 0, "app", "full", false)
		return err
	}))
	ask := func(c *coretest.Core, cookie *http.Cookie) int {
		t.Helper()
		r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, c.URL+"/v1/nothing", nil)
		must(t, err)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		res, err := c.Client.Do(r)
		must(t, err)
		_ = res.Body.Close()
		return res.StatusCode
	}

	one, two := coretest.Process(t, pg, "api"), coretest.Process(t, pg, "api")
	for _, c := range []*coretest.Core{one, two} {
		c.Ready(t)
		// A rota não existe, mas só quem tem sessão fica sabendo: os dois leem a mesma do banco.
		if with, without := ask(c, session.Cookie("app", token)), ask(c, nil); with != http.StatusNotFound || without != http.StatusUnauthorized {
			t.Errorf("got %d with a session and %d without, want 404 and 401", with, without)
		}
	}
	one.Kill(t)
	two.Ready(t)
	one.Restart(t)
	one.Ready(t) // no mesmo endereço
}

func TestFaultInAProcess(t *testing.T) {
	pg := testkit.Postgres(t, "core")
	// Só a compilação com os pontos de parada lê FAULT, e ela recusa um valor errado.
	if code := coretest.Process(t, pg, "api", "FAULT=nonsense").WaitExit(t).ExitCode(); code != 2 {
		t.Errorf("exit code %d, want 2", code)
	}
	// Com a pasta vazia do teste, o processo não acharia os seus segredos.
	coretest.Process(t, pg, "admin", "FAULT=", "SECRETS_DIR="+t.TempDir()).Ready(t)
}

// Sem descritores livres, o vigia que apagaria a pasta do binário não inicia. O limite vale para o processo inteiro,
// e por isso o caso roda em outro.
func TestNoFolderLeftWithoutAGuard(t *testing.T) {
	if os.Getenv("NO_DESCRIPTORS") != "" {
		var limit syscall.Rlimit
		must(t, syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit))
		limit.Cur = 3
		must(t, syscall.Setrlimit(syscall.RLIMIT_NOFILE, &limit))
		coretest.Process(t, nil, "api")
		return
	}
	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestNoFolderLeftWithoutAGuard$") //nolint:gosec // este mesmo teste
	cmd.Env = append(os.Environ(), "NO_DESCRIPTORS=1", "TMPDIR="+dir)
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "too many open files") {
		t.Fatalf("got %v, want the guard not to start:\n%s", err, out)
	}
	left, err := os.ReadDir(dir)
	must(t, err)
	if len(left) != 0 {
		t.Errorf("left %v", left)
	}
}

func TestWorkerWithTheFakeProvider(t *testing.T) {
	pg := testkit.Postgres(t, "core")
	testkit.NATS(t)
	provider := coretest.FakeProvider(t)
	coretest.Fund(t, pg, coretest.Wallet(t, pg, coretest.Customer(t, pg).ID), 1000)
	worker := coretest.Process(t, pg, "worker", "PROVIDER_URL="+provider.URL, "FAULT=worker.published:kill")
	if status, _ := worker.WaitExit(t).Sys().(syscall.WaitStatus); status.Signal() != syscall.SIGKILL {
		t.Errorf("ended with %v, want the fault to kill it", status)
	}
	worker.Restart(t, "FAULT=")
	worker.Ready(t)

	// O provedor chega à rota: grande demais, o aviso é recusado antes de qualquer outra conferência.
	if status, err := provider.Send(t, worker.Addr, coretest.Webhook{ID: "msg_big", Body: make([]byte, 16<<10+1)}); err != nil || status != http.StatusBadRequest {
		t.Errorf("webhook: got %d, %v; want 400", status, err)
	}

	waiting := -1
	for deadline := time.Now().Add(15 * time.Second); waiting != 0 && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		must(t, pg.Owner.QueryRow(t.Context(), "SELECT count(*) FROM outbox_events WHERE published_at IS NULL").Scan(&waiting))
	}
	if waiting != 0 {
		t.Errorf("%d events were not published", waiting)
	}
}
