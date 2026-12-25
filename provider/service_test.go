// Estes testes rodam o binário do provider de verdade, com um receptor de webhooks no lugar do core-worker.
package provider_test

import (
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"flowbank/pkg/messages"
	"flowbank/pkg/testkit"
)

var binary = sync.OnceValues(func() (string, error) {
	dir, err := os.MkdirTemp("", "provider-test")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "provider")
	out, err := exec.Command("go", "build", "-race", "-tags", "faultinject", "-o", path, "flowbank/cmd/provider").CombinedOutput() //nolint:gosec,noctx // argumentos fixos
	if err != nil {
		_, _ = os.Stderr.Write(out)
	}
	return path, err
})

func TestMain(m *testing.M) {
	code := m.Run()
	if path, err := binary(); err == nil {
		_ = os.RemoveAll(filepath.Dir(path))
	}
	os.Exit(code)
}

type delivery struct {
	id, signature string
	timestamp     int64
	body          []byte
	at            time.Time
	Type          string `json:"type"`
	Data          struct {
		ChargeID    string `json:"charge_id"`
		Reference   string `json:"reference"`
		AmountCents int64  `json:"amount_cents"`
	} `json:"data"`
}

// stack é o provider no ar e o que há em volta dele.
type stack struct {
	*testkit.Process
	public, api, data, binary string
	env                       []string
	keys                      []ed25519.PrivateKey
	worker, plain             *http.Client

	mu       sync.Mutex
	received []delivery
	answers  []int // o que responder aos próximos avisos; depois, 204
}

func start(t *testing.T, keys int, env ...string) *stack {
	t.Helper()
	path, err := binary()
	if err != nil {
		t.Fatal(err)
	}
	s := &stack{binary: path, data: filepath.Join(t.TempDir(), "provider.db")}
	ca, dir := newCA(t), t.TempDir()
	cert, key, err := ca.Server("localhost")
	if err != nil {
		t.Fatal(err)
	}
	var webhookKey []byte
	for range keys {
		_, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		der, err := x509.MarshalPKCS8PrivateKey(private)
		if err != nil {
			t.Fatal(err)
		}
		s.keys = append(s.keys, private)
		webhookKey = append(webhookKey, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})...)
	}
	for name, content := range map[string][]byte{"ca.crt": ca.CertPEM, "provider.crt": cert, "provider.key": key, "webhook.key": webhookKey} {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pair, err := tls.X509KeyPair(cert, key)
	if err != nil {
		t.Fatal(err)
	}
	core := httptest.NewUnstartedServer(http.HandlerFunc(s.receive))
	core.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair}}
	core.StartTLS()
	t.Cleanup(core.Close)

	public, internal := freeAddr(t), freeAddr(t)
	s.public, s.api = "http://"+public, "https://"+internal+"/v1"
	s.env = append([]string{
		"SECRETS_DIR=" + dir, "DATA_FILE=" + s.data, "HTTP_ADDR=" + public, "INTERNAL_ADDR=" + internal,
		"WEBHOOK_URL=" + strings.Replace(core.URL, "127.0.0.1", "localhost", 1) + "/webhooks/provider",
		"PROVIDER_PAGE_URL=" + s.public, "RETRY_BASE=50ms", "CHARGE_TTL=", "WEBHOOK_DESTINATION=flowbank-local",
		"OTEL_EXPORTER_OTLP_ENDPOINT=", "FAULT=",
	}, env...)
	s.worker = client(t, ca, ca.Client, "core-worker-client")
	s.plain = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	s.Process = testkit.Start(t, path, []string{"provider", "serve"}, s.env)
	s.ready(t)
	return s
}

func (s *stack) ready(t *testing.T) {
	t.Helper()
	s.WaitReady(t, func() bool {
		status, _, _, err := request(t, s.plain, http.MethodGet, s.public+"/", nil)
		return err == nil && status == http.StatusOK
	})
}

func (s *stack) receive(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	d := delivery{id: r.Header.Get("webhook-id"), signature: r.Header.Get("webhook-signature"), body: body, at: time.Now()}
	d.timestamp, _ = strconv.ParseInt(r.Header.Get("webhook-timestamp"), 10, 64)
	_ = json.Unmarshal(body, &d)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.received = append(s.received, d)
	if len(s.answers) > 0 {
		w.WriteHeader(s.answers[0])
		s.answers = s.answers[1:]
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *stack) deliveries() []delivery {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]delivery(nil), s.received...)
}

// wait espera n avisos ao todo.
func (s *stack) wait(t *testing.T, n int) []delivery {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if got := s.deliveries(); len(got) >= n {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("got %d deliveries, want %d", len(s.deliveries()), n)
		}
	}
}

type charge struct {
	ID          string  `json:"id"`
	Reference   string  `json:"reference"`
	AmountCents int64   `json:"amount_cents"`
	Status      string  `json:"status"`
	SettledAt   *string `json:"settled_at"`
	PaymentURL  string  `json:"payment_url"`
	Code        string  `json:"code"`
}

// call pode ser usada de várias goroutines.
func (s *stack) call(t *testing.T, method, path, body string) (int, charge) {
	t.Helper()
	status, _, text, err := request(t, s.worker, method, s.api+path, strings.NewReader(body))
	var c charge
	if err == nil {
		var into any = &c
		if status != http.StatusOK { // em um problema, status é número
			into = &struct{ Code *string }{&c.Code}
		}
		err = json.Unmarshal([]byte(text), into)
	}
	if err != nil {
		t.Error(err)
	}
	return status, c
}

func (s *stack) create(t *testing.T, amount int64) charge {
	t.Helper()
	reference := uuid.NewString()
	status, c := s.call(t, http.MethodPost, "/charges", `{"reference":"`+reference+`","amount_cents":`+strconv.FormatInt(amount, 10)+`}`)
	if status != http.StatusOK || c.Reference != reference || c.AmountCents != amount || c.Status != "pending" {
		t.Fatalf("create: %d %+v", status, c)
	}
	return c
}

func (s *stack) get(t *testing.T, address string) (int, string) {
	t.Helper()
	status, _, body, err := request(t, s.plain, http.MethodGet, address, nil)
	if err != nil {
		t.Error(err)
	}
	return status, body
}

// submit envia o formulário como o navegador envia, da origem dada.
func (s *stack) submit(t *testing.T, address, origin string, form url.Values) (int, string, error) {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, address, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	response, err := s.plain.Do(r)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	return response.StatusCode, string(body), err
}

func (s *stack) pay(t *testing.T, c charge, account string) (int, string) {
	t.Helper()
	status, body, err := s.submit(t, c.PaymentURL, s.public, url.Values{"action": {"pay"}, "account": {account}})
	if err != nil {
		t.Error(err)
	}
	return status, body
}

func (s *stack) open(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+s.data+"?_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func (s *stack) balance(t *testing.T, account string) (cents int64) {
	t.Helper()
	if err := s.open(t).QueryRowContext(t.Context(), "SELECT balance_cents FROM payer_accounts WHERE id = ?", account).Scan(&cents); err != nil {
		t.Fatal(err)
	}
	return cents
}

// command roda um comando do operador com o serviço no ar, no mesmo arquivo.
func (s *stack) command(t *testing.T, args ...string) (code int, out, errOut string) {
	t.Helper()
	var stdout, stderr strings.Builder
	cmd := exec.CommandContext(t.Context(), s.binary, append([]string{"provider"}, args...)...) //nolint:gosec // binário do teste
	cmd.Env = append(os.Environ(), s.env...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); cmd.ProcessState == nil {
		t.Error(err)
		return -1, "", ""
	}
	return cmd.ProcessState.ExitCode(), stdout.String(), stderr.String()
}

func token(c charge) string { return c.PaymentURL[strings.LastIndex(c.PaymentURL, "/")+1:] }

func TestCreate(t *testing.T) {
	s := start(t, 2) // duas chaves, como durante uma troca: o endereço vem da primeira
	reference := uuid.NewString()
	body := `{"reference":"` + reference + `","amount_cents":1500}`

	var wg sync.WaitGroup
	got := make([]charge, 20)
	for i := range got {
		wg.Go(func() {
			var status int
			if status, got[i] = s.call(t, http.MethodPost, "/charges", body); status != http.StatusOK {
				t.Errorf("%d %+v", status, got[i])
			}
		})
	}
	wg.Wait()
	for _, c := range got[1:] {
		if c.ID != got[0].ID || c.PaymentURL != got[0].PaymentURL {
			t.Fatalf("two charges: %+v and %+v", got[0], c)
		}
	}
	want, err := hkdf.Key(sha256.New, s.keys[0].Seed(), nil, "flowbank-payment-page-v1\n"+reference, 32)
	if err != nil {
		t.Fatal(err)
	}
	if u := s.public + "/pay/" + base64.RawURLEncoding.EncodeToString(want); got[0].PaymentURL != u || got[0].SettledAt != nil {
		t.Errorf("got %+v; want %s", got[0], u)
	}
	for _, file := range []string{s.data, s.data + "-wal"} {
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(content), token(got[0])) {
			t.Errorf("%s holds the token", file)
		}
	}

	for name, tc := range map[string]struct {
		method, path, body string
		status             int
		code               string
	}{
		"another amount": {http.MethodPost, "/charges", `{"reference":"` + reference + `","amount_cents":1501}`, 409, "reference_conflict"},
		"zero":           {http.MethodPost, "/charges", `{"reference":"` + uuid.NewString() + `","amount_cents":0}`, 400, "invalid_request"},
		"above the top":  {http.MethodPost, "/charges", `{"reference":"` + uuid.NewString() + `","amount_cents":1000001}`, 400, "invalid_request"},
		"no reference":   {http.MethodPost, "/charges", `{"amount_cents":10}`, 400, "invalid_request"},
		"unknown":        {http.MethodGet, "/charges/by-reference/" + uuid.NewString(), "", 404, "not_found"},
		"bad cursor":     {http.MethodGet, "/charges?settled_from=2026-01-01T00:00:00Z&cursor=x", "", 400, "invalid_request"},
	} {
		if status, c := s.call(t, tc.method, tc.path, tc.body); status != tc.status || c.Code != tc.code {
			t.Errorf("%s: %d %q", name, status, c.Code)
		}
	}
	if status, c := s.call(t, http.MethodGet, "/charges/by-reference/"+reference, ""); status != 200 || c.ID != got[0].ID || c.AmountCents != 1500 || c.PaymentURL != "" {
		t.Errorf("read: %d %+v", status, c)
	}
	if strings.Contains(s.Output(), token(got[0])) {
		t.Error("the log holds the token")
	}
}

func TestBusyFile(t *testing.T) {
	s := start(t, 1)
	tx, err := s.open(t).Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Close() }()
	if _, err := tx.ExecContext(t.Context(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	released := make(chan struct{})
	go func() {
		defer close(released)
		time.Sleep(6 * time.Second) // mais que o busy_timeout de 5 s, menos que o prazo de 10 s do pedido
		_, _ = tx.ExecContext(t.Context(), "COMMIT")
	}()
	s.create(t, 100)
	<-released
}

func TestPage(t *testing.T) {
	s := start(t, 1)
	c := s.create(t, 123456)
	status, header, body, err := request(t, s.plain, http.MethodGet, c.PaymentURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{`lang="pt-BR"`, "R$ 1.234,56", "Conta fictícia A", "Pagar", "Recusar", "Aguardando pagamento"} {
		if !strings.Contains(body, text) {
			t.Errorf("no %q in %s", text, body)
		}
	}
	if strings.Contains(body, "<script") || status != 200 {
		t.Errorf("%d %s", status, body)
	}
	for name, want := range map[string]string{
		"Content-Security-Policy": "default-src 'self'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'",
		"X-Content-Type-Options":  "nosniff", "Cache-Control": "no-store", "Referrer-Policy": "origin",
	} {
		if got := header.Get(name); got != want {
			t.Errorf("%s = %q", name, got)
		}
	}
	if status, css := s.get(t, s.public+"/style.css"); status != 200 || !strings.Contains(css, "{") {
		t.Errorf("style: %d", status)
	}

	last := "A"
	if strings.HasSuffix(c.PaymentURL, "A") {
		last = "E"
	}
	wrong, wrongBody := s.get(t, c.PaymentURL[:len(c.PaymentURL)-1]+last)
	none, noneBody := s.get(t, s.public+"/pay/nothing")
	if wrong != 404 || none != 404 || wrongBody != noneBody || !strings.Contains(noneBody, "não encontrada") {
		t.Errorf("%d %d\n%s\n%s", wrong, none, wrongBody, noneBody)
	}
	if status, body := s.get(t, s.public+"/elsewhere"); status != 404 || !strings.Contains(body, "não encontrada") {
		t.Errorf("%d %s", status, body)
	}

	pay := url.Values{"action": {"pay"}, "account": {"a"}}
	for name, tc := range map[string]struct {
		address, origin string
		form            url.Values
		status          int
		text            string
	}{
		"another origin":  {c.PaymentURL, "http://other.example", pay, 403, "outro site"},
		"no action":       {c.PaymentURL, s.public, url.Values{"account": {"a"}}, 400, "Não foi possível entender"},
		"no such account": {c.PaymentURL, s.public, url.Values{"action": {"pay"}, "account": {"z"}}, 400, "Não foi possível entender"},
		"body too large":  {c.PaymentURL, s.public, url.Values{"action": {"pay"}, "account": {strings.Repeat("a", 8<<10)}}, 400, "Não foi possível entender"},
		"wrong token":     {s.public + "/pay/nothing", s.public, pay, 404, "não encontrada"},
	} {
		if status, body, err := s.submit(t, tc.address, tc.origin, tc.form); err != nil || status != tc.status || !strings.Contains(body, tc.text) {
			t.Errorf("%s: %d %v %s", name, status, err, body)
		}
	}
	if got := s.balance(t, "a"); got != 10000000 {
		t.Errorf("balance %d", got)
	}
	if strings.Contains(s.Output(), token(c)) {
		t.Error("the log holds the token")
	}
}

func TestPayAndDecline(t *testing.T) {
	s := start(t, 2)
	c := s.create(t, 6000)

	if status, body := s.pay(t, c, "c"); status != 422 || !strings.Contains(body, "saldo") || !strings.Contains(body, "Pagar") {
		t.Errorf("no funds: %d %s", status, body)
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if status, body := s.pay(t, c, "a"); status != http.StatusSeeOther {
				t.Errorf("%d %s", status, body)
			}
		})
	}
	wg.Wait()
	if got := s.balance(t, "a"); got != 10000000-6000 {
		t.Fatalf("balance %d: not one debit", got)
	}
	if status, body := s.get(t, c.PaymentURL); status != 200 || !strings.Contains(body, "Pago") || strings.Contains(body, "<form") {
		t.Errorf("%d %s", status, body)
	}
	first := s.wait(t, 1)[0]
	if first.Type != "charge.paid" || first.Data.ChargeID != c.ID || first.Data.Reference != c.Reference || first.Data.AmountCents != 6000 {
		t.Errorf("%s", first.body)
	}
	for _, key := range s.keys {
		if !messages.VerifyWebhook([]ed25519.PublicKey{key.Public().(ed25519.PublicKey)}, "flowbank-local", first.id, time.Unix(first.timestamp, 0), first.body, first.signature) { //nolint:errcheck // tipo fixo
			t.Errorf("not signed by every key: %s", first.signature)
		}
	}

	d := s.create(t, 700)
	if status, body, err := s.submit(t, d.PaymentURL, s.public, url.Values{"action": {"decline"}}); err != nil || status != http.StatusSeeOther {
		t.Fatalf("%d %v %s", status, err, body)
	}
	s.pay(t, d, "a")
	if _, got := s.call(t, http.MethodGet, "/charges/by-reference/"+d.Reference, ""); got.Status != "declined" || got.SettledAt != nil {
		t.Errorf("%+v", got)
	}
	if _, body := s.get(t, d.PaymentURL); !strings.Contains(body, "Recusado") {
		t.Error(body)
	}
	all := s.wait(t, 2)
	time.Sleep(300 * time.Millisecond)
	if all[1].Type != "charge.declined" || len(s.deliveries()) != 2 || s.balance(t, "a") != 10000000-6000 {
		t.Errorf("%d deliveries, %s", len(s.deliveries()), all[1].body)
	}
}

func TestExpiry(t *testing.T) {
	s := start(t, 1, "CHARGE_TTL=1s")
	c := s.create(t, 100)
	if d := s.wait(t, 1)[0]; d.Type != "charge.expired" || d.Data.Reference != c.Reference {
		t.Errorf("%s", d.body)
	}
	if _, body := s.pay(t, c, "a"); strings.Contains(body, "Pago") {
		t.Error(body)
	}
	if _, body := s.get(t, c.PaymentURL); !strings.Contains(body, "Vencida") || strings.Contains(body, "<form") {
		t.Error(body)
	}
	if _, got := s.call(t, http.MethodGet, "/charges/by-reference/"+c.Reference, ""); got.Status != "expired" || got.SettledAt != nil || s.balance(t, "a") != 10000000 {
		t.Errorf("%+v", got)
	}
}

func TestRetries(t *testing.T) {
	s := start(t, 1, "RETRY_BASE=1100ms")
	s.mu.Lock()
	s.answers = []int{500, 500}
	s.mu.Unlock()
	s.pay(t, s.create(t, 100), "a")
	got := s.wait(t, 3)
	if got[0].id != got[1].id || got[1].id != got[2].id || got[0].id == "" {
		t.Errorf("ids %q %q %q", got[0].id, got[1].id, got[2].id)
	}
	if got[0].signature == got[1].signature || got[1].signature == got[2].signature {
		t.Error("a signature was repeated")
	}
	if first, second := got[1].at.Sub(got[0].at), got[2].at.Sub(got[1].at); first < 1100*time.Millisecond || second < 2200*time.Millisecond {
		t.Errorf("waited %v and %v", first, second)
	}
	time.Sleep(time.Second)
	if n := len(s.deliveries()); n != 3 {
		t.Errorf("%d deliveries after success", n)
	}
}

func TestCrashAfterPaying(t *testing.T) {
	s := start(t, 1, "FAULT=provider.paid:kill", "RETRY_BASE=2s")
	c := s.create(t, 1000)
	if status, _, err := s.submit(t, c.PaymentURL, s.public, url.Values{"action": {"pay"}, "account": {"a"}}); err == nil {
		t.Fatalf("answered %d; want the process to die", status)
	}
	s.WaitExit(t)
	s.Restart(t, "FAULT=")
	s.ready(t)
	if d := s.wait(t, 1)[0]; d.Type != "charge.paid" || d.Data.Reference != c.Reference {
		t.Errorf("%s", d.body)
	}
	if _, body := s.get(t, c.PaymentURL); !strings.Contains(body, "Pago") {
		t.Error(body)
	}
	s.pay(t, c, "a")
	if got := s.balance(t, "a"); got != 10000000-1000 {
		t.Errorf("balance %d: not one debit", got)
	}
}

func TestCommands(t *testing.T) {
	s := start(t, 1)
	before := time.Now().Add(-time.Second).UTC().Format(time.RFC3339)
	paid, pending := s.create(t, 5000), s.create(t, 200)

	// Os dois processos ao mesmo tempo, escrevendo no mesmo arquivo.
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if code, out, errOut := s.command(t, "account", "fund", "c", "100"); code != 0 || !strings.Contains(out, "R$") {
				t.Errorf("fund: %d %q %q", code, out, errOut)
			}
		})
		wg.Go(func() { s.create(t, 10) })
	}
	wg.Go(func() { s.pay(t, paid, "c") })
	wg.Wait()
	if got := s.balance(t, "c"); got != 5000+1000-5000 {
		t.Fatalf("balance %d", got)
	}

	code, out, errOut := s.command(t, "charge", "show", paid.Reference)
	for _, text := range []string{paid.Reference, "R$ 50,00", "paid", "conta: c"} {
		if code != 0 || !strings.Contains(out, text) {
			t.Errorf("show: %d, no %q in %q %q", code, text, out, errOut)
		}
	}
	if strings.Contains(out+errOut, token(paid)) || strings.Contains(out, "/pay/") {
		t.Errorf("show gives the address: %q", out)
	}
	if code, out, errOut := s.command(t, "charge", "return", paid.Reference); code != 0 || !strings.Contains(out, "returned") {
		t.Errorf("return: %d %q %q", code, out, errOut)
	}
	if got := s.balance(t, "c"); got != 6000 {
		t.Errorf("balance after return %d", got)
	}
	if _, body := s.get(t, paid.PaymentURL); !strings.Contains(body, "Devolvida") {
		t.Error(body)
	}

	for name, tc := range map[string]struct {
		code int
		args []string
	}{
		"returned twice":     {1, []string{"charge", "return", paid.Reference}},
		"return pending":     {1, []string{"charge", "return", pending.Reference}},
		"unknown reference":  {1, []string{"charge", "show", uuid.NewString()}},
		"address as input":   {2, []string{"charge", "show", paid.PaymentURL}},
		"unknown account":    {1, []string{"account", "fund", "z", "100"}},
		"negative":           {2, []string{"account", "fund", "c", "-100"}},
		"not a whole number": {2, []string{"account", "fund", "c", "1.5"}},
		"too much":           {1, []string{"account", "fund", "c", "9223372036854775807"}},
		"missing argument":   {2, []string{"account", "fund", "c"}},
	} {
		code, out, errOut := s.command(t, tc.args...)
		if code != tc.code || errOut == "" || strings.Contains(out+errOut, token(paid)) {
			t.Errorf("%s: %d %q %q", name, code, out, errOut)
		}
	}
	if got := s.balance(t, "c"); got != 6000 {
		t.Errorf("balance after refusals %d", got)
	}

	// A lista tem só as pagas, da mais antiga para a mais nova, com a devolvida, de 100 em 100.
	for range 100 {
		s.pay(t, s.create(t, 1), "a")
	}
	var all []charge
	for cursor, pages := "", 0; ; pages++ {
		status, _, text, err := request(t, s.worker, http.MethodGet, s.api+"/charges?settled_from="+before+cursor, nil)
		var page struct {
			Items      []charge `json:"items"`
			NextCursor *string  `json:"next_cursor"`
		}
		if err != nil || status != 200 || json.Unmarshal([]byte(text), &page) != nil || pages > 2 {
			t.Fatalf("%d %v %s", status, err, text)
		}
		all = append(all, page.Items...)
		if page.NextCursor == nil {
			break
		}
		cursor = "&cursor=" + url.QueryEscape(*page.NextCursor)
	}
	if len(all) != 101 || all[0].Reference != paid.Reference || all[0].Status != "returned" || all[0].SettledAt == nil {
		t.Fatalf("%d charges, first %+v", len(all), all[0])
	}
	seen := regexp.MustCompile(`^ch_`)
	ids := map[string]bool{}
	for i, c := range all {
		if !seen.MatchString(c.ID) || ids[c.ID] || i > 0 && *c.SettledAt < *all[i-1].SettledAt {
			t.Fatalf("item %d: %+v", i, c)
		}
		ids[c.ID] = true
	}
}

// O serviço volta depois de parado por mais de um dia: o que passou de 24 h não sai mais, e não atrasa o resto.
func TestStaleQueue(t *testing.T) {
	s := start(t, 1)
	c := s.create(t, 100)
	s.Kill(t)
	db := s.open(t)
	insert := func(id string, happened, next time.Time) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), "INSERT INTO webhook_deliveries (id, charge_id, body, attempts, next_attempt_at) VALUES (?, ?, ?, 2, ?)",
			id, c.ID, `{"type":"charge.paid","timestamp":"`+happened.UTC().Format(time.RFC3339)+`"}`,
			next.UTC().Format("2006-01-02T15:04:05.000000Z")); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-25 * time.Hour)
	for i := range 400 { // muito mais que um lote, e todos na frente do recente
		insert("msg_old"+strconv.Itoa(i), old, old.Add(4*time.Second))
	}
	insert("msg_recent", time.Now().Add(-23*time.Hour), time.Now().Add(-time.Second))
	s.Restart(t)
	s.ready(t)
	began := time.Now()
	got := s.wait(t, 1)
	if waited := time.Since(began); waited > 2*time.Second {
		t.Errorf("the recent one waited %v", waited)
	}
	time.Sleep(time.Second)
	if got = s.deliveries(); len(got) != 1 || got[0].id != "msg_recent" {
		t.Errorf("%d deliveries, first %q", len(got), got[0].id)
	}
	var untouched int
	if err := db.QueryRowContext(t.Context(), "SELECT count(*) FROM webhook_deliveries WHERE next_attempt_at = '9999' AND attempts = 2 AND delivered_at IS NULL").Scan(&untouched); err != nil || untouched != 400 {
		t.Errorf("%d given up without an attempt, %v; want 400", untouched, err)
	}
}

func TestRetriesBelowASecond(t *testing.T) {
	s := start(t, 1, "RETRY_BASE=10ms")
	s.mu.Lock()
	s.answers = []int{500, 500}
	s.mu.Unlock()
	s.pay(t, s.create(t, 100), "a")
	got := s.wait(t, 3)
	for i := 1; i < 3; i++ {
		if got[i].id != got[0].id || string(got[i].body) != string(got[0].body) || got[i].timestamp <= got[i-1].timestamp || got[i].signature == got[i-1].signature {
			t.Errorf("attempt %d: id %q, at %d after %d", i+1, got[i].id, got[i].timestamp, got[i-1].timestamp)
		}
	}
}

// Só o 204 diz que o aviso foi gravado.
func TestOnlyNoContentConfirms(t *testing.T) {
	s := start(t, 1)
	s.mu.Lock()
	s.answers = []int{200, 202}
	s.mu.Unlock()
	s.pay(t, s.create(t, 100), "a")
	s.wait(t, 3)
	time.Sleep(1500 * time.Millisecond)
	if n := len(s.deliveries()); n != 3 {
		t.Errorf("%d deliveries, want 3: two refused and the 204", n)
	}
}

func TestOneJSONBody(t *testing.T) {
	s := start(t, 1)
	for name, tail := range map[string]string{"text after": "XYZ", "another value": "{}", "too large": strings.Repeat(" ", 70_000)} {
		reference := uuid.NewString()
		if status, c := s.call(t, http.MethodPost, "/charges", `{"reference":"`+reference+`","amount_cents":1}`+tail); status != 400 || c.Code != "invalid_request" {
			t.Errorf("%s: %d %q", name, status, c.Code)
		}
		if status, _ := s.call(t, http.MethodGet, "/charges/by-reference/"+reference, ""); status != 404 {
			t.Errorf("%s: a charge was created (%d)", name, status)
		}
	}
}
