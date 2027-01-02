package cmd_test

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"flowbank/core/migrations"
)

// extra vai em todo corpo que cria algo: são campos que existem no banco, ou que alguém tentaria, e nenhum é do contrato.
const extra = `,"role":"admin","status":"closed","initiated_by":"00000000-0000-0000-0000-000000000001","user_id":"00000000-0000-0000-0000-000000000001",` +
	`"balance_cents":999999,"daily_limit_cents":99999999,"type":"deposit"`

// flow é o FlowBank no ar para três pessoas, com o que cada carteira deveria ter, calculado aqui.
type flow struct {
	*world
	api      string
	owner    *pgx.Conn
	contract *openapi3.T
	later    map[string]bool // operações do contrato que são da etapa 2
	people   []*customer
	want     map[uuid.UUID]int64 // por carteira
	credited int64
	moves    []move
}

type customer struct {
	name    string
	id      uuid.UUID
	wallets []uuid.UUID
	cookies map[string]string
}

// move é uma transação como ela deveria ter ficado registrada.
type move struct {
	kind, status string
	id, author   uuid.UUID
	cents        int64
	trace        string // só a recusa o mostra a quem pediu
	after        time.Time
	before       time.Time
}

// reply junta os campos que o teste usa de todas as respostas.
type reply struct {
	status        int
	raw           string
	ID            uuid.UUID  `json:"id"`
	Status        any        `json:"status"` // texto em um depósito, número em um erro
	Code          string     `json:"code"`
	TraceID       string     `json:"trace_id"`
	Kind          string     `json:"kind"`
	BalanceCents  int64      `json:"balance_cents"`
	PaymentURL    string     `json:"payment_url"`
	TransactionID uuid.UUID  `json:"transaction_id"`
	ReadAt        *time.Time `json:"read_at"`
	Unread        int        `json:"unread_count"`
	Items         []reply    `json:"items"`
	Stage         string     `json:"stage"`
	Secret        string     `json:"secret"`
	RecoveryCodes []string   `json:"recovery_codes"`
}

func (f *flow) call(t *testing.T, c *customer, method, path, key, body string) (r reply) {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), method, f.api+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Traceparent", "00-"+forgedTrace+"-00f067aa0ba902b7-01") // de fora: não pode virar o nosso
	if key != "" {
		request.Header.Set("Idempotency-Key", key)
	}
	for name, value := range c.cookies {
		request.AddCookie(&http.Cookie{Name: name, Value: value}) //nolint:gosec // é o pedido do navegador, não a resposta
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	for _, cookie := range response.Cookies() {
		c.cookies[cookie.Name] = cookie.Value
	}
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &r); err != nil {
			t.Fatalf("%s %s: %v in %s", method, path, err, raw)
		}
	}
	r.status, r.raw = response.StatusCode, string(raw)
	return r
}

const forgedTrace = "4bf92f3577b34da6a3ce929d0e0e4736"

func (f *flow) must(t *testing.T, status int, c *customer, method, path, key, body string) reply {
	t.Helper()
	r := f.call(t, c, method, path, key, body)
	if r.status != status {
		t.Fatalf("%s: %s %s: got %d %s, want %d", c.name, method, path, r.status, r.raw, status)
	}
	return r
}

// check confere, depois de cada passo, o saldo de cada pessoa pela API, a soma do sistema e a reconciliação.
func (f *flow) check(t *testing.T, step string) {
	t.Helper()
	for _, c := range f.people {
		got, want := map[uuid.UUID]int64{}, map[uuid.UUID]int64{}
		for _, w := range f.must(t, http.StatusOK, c, http.MethodGet, "/v1/wallets", "", "").Items {
			got[w.ID] = w.BalanceCents
		}
		for _, id := range c.wallets {
			want[id] = f.want[id]
		}
		if !maps.Equal(got, want) {
			t.Errorf("%s: wallets of %s: got %v, want %v", step, c.name, got, want)
		}
	}
	// O que há nas carteiras é o que entrou pelo provedor, cuja conta fica devendo o mesmo tanto.
	var wallets, all int64
	if err := f.owner.QueryRow(t.Context(), "SELECT coalesce(sum(balance_cents) FILTER (WHERE kind = 'wallet'), 0)::bigint, sum(balance_cents)::bigint FROM accounts").
		Scan(&wallets, &all); err != nil {
		t.Fatal(err)
	}
	if wallets != f.credited || all != 0 {
		t.Errorf("%s: the wallets add up to %d and the system to %d, want %d and 0", step, wallets, all, f.credited)
	}
	query, err := migrations.FS.ReadFile("reconciliation.sql")
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := f.owner.Query(t.Context(), string(query)) // CollectRows devolve o erro
	findings, err := pgx.CollectRows(rows, pgx.RowToMap)
	if err != nil {
		t.Fatal(err)
	}
	for _, finding := range findings {
		t.Errorf("%s: reconciliation: %v", step, finding)
	}
	if t.Failed() {
		t.FailNow() // o passo seguinte só repetiria a diferença
	}
}

func (f *flow) signUp(t *testing.T, name string) *customer {
	t.Helper()
	c := &customer{name: name, cookies: map[string]string{}}
	c.id = f.must(t, http.StatusCreated, c, http.MethodPost, "/v1/users", "",
		fmt.Sprintf(`{"email":"%s@example.com","display_name":%q,"password":"uma senha bem longa"%s}`, strings.ToLower(name), name, extra)).ID
	return c
}

func (f *flow) wallet(t *testing.T, c *customer) uuid.UUID {
	t.Helper()
	id := f.must(t, http.StatusCreated, c, http.MethodPost, "/v1/wallets", "", `{"name":"Dia a dia"`+extra+`}`).ID
	c.wallets, f.want[id] = append(c.wallets, id), 0
	return id
}

// deposit pede um depósito e espera a cobrança.
func (f *flow) deposit(t *testing.T, c *customer, wallet uuid.UUID, cents int64) (id uuid.UUID, page string) {
	t.Helper()
	id = f.must(t, http.StatusAccepted, c, http.MethodPost, "/v1/deposits", uuid.NewString(),
		fmt.Sprintf(`{"wallet_id":%q,"amount_cents":%d%s}`, wallet, cents, extra)).ID
	eventually(t, 20*time.Second, "charge", func() bool {
		r := f.must(t, http.StatusOK, c, http.MethodGet, "/v1/deposits/"+id.String(), "", "")
		page = r.PaymentURL
		return r.Status == "awaiting_payment"
	})
	return id, page
}

var payer = regexp.MustCompile(`<option value="([^"]+)">`)

// pay paga na página do provedor, como o navegador: abre, escolhe a primeira conta, envia e segue o redirecionamento.
func (f *flow) pay(t *testing.T, c *customer, deposit, wallet uuid.UUID, page string, cents int64) {
	t.Helper()
	open := func(method, body string) string {
		request, err := http.NewRequestWithContext(t.Context(), method, page, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = response.Body.Close() }()
		html, err := io.ReadAll(response.Body)
		if err != nil || response.StatusCode != http.StatusOK {
			t.Fatalf("payment page: %d, %v, %s", response.StatusCode, err, html)
		}
		return string(html)
	}
	account := payer.FindStringSubmatch(open(http.MethodGet, ""))
	if account == nil {
		t.Fatal("the payment page offers no account")
	}
	after := f.now(t)
	if html := open(http.MethodPost, url.Values{"action": {"pay"}, "account": {account[1]}}.Encode()); !strings.Contains(html, `<p class="status">Pago</p>`) {
		t.Fatalf("not paid: %s", html)
	}
	var r reply
	eventually(t, 20*time.Second, "credit", func() bool {
		r = f.must(t, http.StatusOK, c, http.MethodGet, "/v1/deposits/"+deposit.String(), "", "")
		return r.Status == "credited"
	})
	f.want[wallet] += cents
	f.credited += cents
	f.moves = append(f.moves, move{"deposit", "completed", r.TransactionID, c.id, cents, "", after, f.now(t)})
}

func order(from, to uuid.UUID, cents int64) string {
	return fmt.Sprintf(`{"source_wallet_id":%q,"destination_wallet_id":%q,"amount_cents":%d%s}`, from, to, cents, extra)
}

func (f *flow) transfer(t *testing.T, c *customer, key string, from, to uuid.UUID, cents int64) uuid.UUID {
	t.Helper()
	after := f.now(t)
	id := f.must(t, http.StatusCreated, c, http.MethodPost, "/v1/transfers", key, order(from, to, cents)).ID
	f.want[from] -= cents
	f.want[to] += cents
	f.moves = append(f.moves, move{"transfer", "completed", id, c.id, cents, "", after, f.now(t)})
	return id
}

// now é a hora do banco, que é a dos registros.
func (f *flow) now(t *testing.T) (now time.Time) {
	t.Helper()
	if err := f.owner.QueryRow(t.Context(), "SELECT clock_timestamp()").Scan(&now); err != nil {
		t.Fatal(err)
	}
	return now
}

func startFlow(t *testing.T) *flow {
	t.Helper()
	w := startWorld(t)
	w.start(t, w.secrets(t, "core migrate"), "core migrate").wantExit(t, 0, time.Minute)
	w.start(t, w.secrets(t, "nats-setup"), "core nats-setup").wantExit(t, 0, time.Minute)

	// Cada um precisa do endereço do outro ao iniciar.
	webhooks, page := freeAddr(t), freeAddr(t)
	provider := w.start(t, w.secrets(t, "provider serve"), "provider serve", "RETRY_BASE=100ms",
		"HTTP_ADDR="+page, "PROVIDER_PAGE_URL=http://"+page, "WEBHOOK_URL=https://"+webhooks+"/webhooks/provider")
	w.start(t, w.secrets(t, "core worker"), "core worker", "RETRY_BASE=100ms",
		"INTERNAL_ADDR="+webhooks, "PROVIDER_PAGE_URL=http://"+page, "PROVIDER_URL=https://"+provider.internal+"/v1")
	api := w.start(t, w.secrets(t, "core api"), "core api")
	w.ready(t, "http://"+page+"/")
	w.ready(t, "https://"+webhooks+"/readyz")
	w.ready(t, "http://"+api.addr+"/readyz")

	return &flow{world: w, api: "http://" + api.addr, owner: w.core.Connect(t, "core_owner"), contract: contract(t, "app"), later: laterForCustomers, want: map[uuid.UUID]int64{}}
}

func contract(t *testing.T, audience string) *openapi3.T {
	t.Helper()
	c, err := openapi3.NewLoader().LoadFromFile("../api/" + audience + ".openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func code(code string) string { return fmt.Sprintf(`{"code":%q}`, code) }

// login entra só com a senha e confere em que etapa a sessão ficou.
func (f *flow) login(t *testing.T, c *customer, stage string) {
	t.Helper()
	r := f.must(t, http.StatusOK, c, http.MethodPost, "/v1/sessions", "",
		fmt.Sprintf(`{"email":"%s@example.com","password":"uma senha bem longa"%s}`, strings.ToLower(c.name), extra))
	if r.Stage != stage {
		t.Fatalf("%s: got %s, want the stage %s", c.name, r.raw, stage)
	}
}

// secondFactor liga o segundo fator, entra com ele e, acima de R$ 1.000,00 no dia, só envia depois do código. Regra 11.
func (f *flow) secondFactor(t *testing.T, c *customer, from, to uuid.UUID) {
	const part = 60_000 // uma parte fica abaixo de R$ 1.000,00; duas passam
	second := uuid.NewString()
	refused := func(why string) {
		t.Helper()
		if r := f.must(t, http.StatusForbidden, c, http.MethodPost, "/v1/transfers", second, order(from, to, part)); r.Code != why {
			t.Fatalf("got %s, want %s", r.raw, why)
		}
	}
	f.transfer(t, c, uuid.NewString(), from, to, part)
	refused("second_factor_required")

	phone := newDevice(t, f.must(t, http.StatusOK, c, http.MethodPost, "/v1/me/second-factor", "", `{"password":"uma senha bem longa"}`).Secret)
	recovery := f.must(t, http.StatusOK, c, http.MethodPost, "/v1/me/second-factor/confirm", "", code(phone.code(t))).RecoveryCodes
	refused("second_factor_too_new")
	// Simulado: as 24 horas de espera.
	if tag, err := f.owner.Exec(t.Context(), "UPDATE second_factors SET confirmed_at = confirmed_at - interval '24 hours' WHERE user_id = $1", c.id); err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("second factor of %s: %v, %v", c.name, tag, err)
	}

	leave := func() { f.must(t, http.StatusNoContent, c, http.MethodDelete, "/v1/sessions/current", "", "") }
	leave()
	f.login(t, c, "second_factor")
	f.must(t, http.StatusUnauthorized, c, http.MethodGet, "/v1/wallets", "", "") // só a senha não basta
	f.must(t, http.StatusOK, c, http.MethodPost, "/v1/sessions/current/second-factor", "", code(phone.code(t)))
	f.must(t, http.StatusOK, c, http.MethodGet, "/v1/wallets", "", "")
	leave()
	// Quem entra com um código de recuperação não provou que tem o aparelho: enviar ainda pede o código.
	f.login(t, c, "second_factor")
	f.must(t, http.StatusOK, c, http.MethodPost, "/v1/sessions/current/second-factor", "", code(recovery[0]))
	refused("step_up_required")
	f.must(t, http.StatusOK, c, http.MethodPost, "/v1/sessions/current/step-up", "", code(phone.code(t)))
	f.transfer(t, c, second, from, to, part)

	f.must(t, http.StatusNoContent, c, http.MethodDelete, "/v1/me/second-factor", "", "")
	leave()
	f.login(t, c, "full")
}

// administrator cria o administrador pela CLI, entra com o segundo fator e chama todas as operações do contrato dele.
func (f *flow) administrator(t *testing.T) {
	const name = "Rita"
	_, phone := f.createAdmin(t, "rita@example.com", name, "uma senha bem longa")
	r := f.start(t, f.secrets(t, "core admin"), "core admin")
	f.ready(t, "http://"+r.addr+"/readyz")
	a := &flow{world: f.world, api: "http://" + r.addr, owner: f.owner, contract: contract(t, "admin"), later: laterForAdmins, want: f.want}
	rita := &customer{name: name, cookies: map[string]string{}}
	a.login(t, rita, "second_factor")
	a.must(t, http.StatusUnauthorized, rita, http.MethodGet, "/v1/me", "", "")
	a.must(t, http.StatusOK, rita, http.MethodPost, "/v1/sessions/current/second-factor", "", code(phone.code(t)))
	a.must(t, http.StatusOK, rita, http.MethodPost, "/v1/sessions/current/step-up", "", code(phone.code(t)))
	a.must(t, http.StatusOK, rita, http.MethodGet, "/v1/me", "", "")
	a.findsCustomer(t, rita, f.people[0])
	f.freezeAndUnfreeze(t, a, rita)
	a.implemented(t, rita)
	a.login(t, rita, "second_factor")
}

// freezeAndUnfreeze bloqueia a carteira de Ana e a libera: um administrador pede o desbloqueio e só outro o confirma.
func (f *flow) freezeAndUnfreeze(t *testing.T, a *flow, rita *customer) {
	t.Helper()
	const name = "Lia"
	_, phone := f.createAdmin(t, "lia@example.com", name, "uma senha bem longa")
	lia := &customer{name: name, cookies: map[string]string{}}
	a.login(t, lia, "second_factor")
	a.must(t, http.StatusOK, lia, http.MethodPost, "/v1/sessions/current/second-factor", "", code(phone.code(t)))
	a.must(t, http.StatusOK, lia, http.MethodPost, "/v1/sessions/current/step-up", "", code(phone.code(t)))

	ana, bia := f.people[0], f.people[1]
	from, to := ana.wallets[0], bia.wallets[0]
	act := func(kind string) reply {
		return a.must(t, http.StatusCreated, rita, http.MethodPost, "/v1/actions", "",
			fmt.Sprintf(`{"kind":%q,"wallet_id":%q,"reason":"suspeita de golpe"}`, kind, from))
	}
	act("freeze_wallet")
	if r := f.must(t, http.StatusUnprocessableEntity, ana, http.MethodPost, "/v1/transfers", uuid.NewString(), order(from, to, 500)); r.Code != "wallet_frozen" {
		t.Fatalf("frozen wallet: got %s, want wallet_frozen", r.raw)
	}
	confirm := "/v1/actions/" + act("unfreeze_wallet").ID.String() + "/confirm"
	a.must(t, http.StatusForbidden, rita, http.MethodPost, confirm, "", "")
	a.must(t, http.StatusOK, lia, http.MethodPost, confirm, "", "")
	f.transfer(t, ana, uuid.NewString(), from, to, 500)
}

// findsCustomer busca who pelo e-mail e abre a ficha, que mostra as carteiras dele com o saldo de cada uma.
func (f *flow) findsCustomer(t *testing.T, admin, who *customer) {
	t.Helper()
	found := f.must(t, http.StatusOK, admin, http.MethodGet, "/v1/customers?q="+strings.ToLower(who.name)+"@example.com", "", "")
	if len(found.Items) != 1 || found.Items[0].ID != who.id {
		t.Fatalf("search for %s: got %s", who.name, found.raw)
	}
	r := f.must(t, http.StatusOK, admin, http.MethodGet, "/v1/customers/"+who.id.String(), "", "")
	var detail struct{ Wallets []reply }
	if err := json.Unmarshal([]byte(r.raw), &detail); err != nil {
		t.Fatal(err)
	}
	var got []uuid.UUID
	for _, w := range detail.Wallets {
		got = append(got, w.ID)
		if w.BalanceCents != f.want[w.ID] {
			t.Errorf("wallet %s of %s: got %d, want %d", w.ID, who.name, w.BalanceCents, f.want[w.ID])
		}
	}
	if !slices.Equal(got, who.wallets) {
		t.Errorf("wallets of %s: got %v, want %v", who.name, got, who.wallets)
	}
}

// TestFlow é a etapa 1 inteira, pelas rotas HTTP e pela página do provedor, com os binários de verdade.
func TestFlow(t *testing.T) {
	f := startFlow(t)
	ana, bia, caio := f.signUp(t, "Ana"), f.signUp(t, "Bia"), f.signUp(t, "Caio")
	f.people = []*customer{ana, bia, caio}
	f.check(t, "sign up")
	if n := count(t, f.owner, "SELECT count(*) FROM users WHERE role = 'customer' AND disabled_at IS NULL AND daily_limit_cents = 500000"); n != 3 {
		t.Errorf("%d ordinary customers, want 3: an extra field changed one", n)
	}
	f.must(t, http.StatusNoContent, bia, http.MethodDelete, "/v1/sessions/current", "", "")
	f.login(t, bia, "full")

	a, savings, b, c := f.wallet(t, ana), f.wallet(t, ana), f.wallet(t, bia), f.wallet(t, caio)
	f.check(t, "wallets")

	for _, d := range []struct {
		who    *customer
		wallet uuid.UUID
		cents  int64
	}{{ana, a, 50_000}, {bia, b, 20_000}, {caio, c, 10_000}} {
		id, page := f.deposit(t, d.who, d.wallet, d.cents)
		f.check(t, "deposit of "+d.who.name+" not paid yet")
		f.pay(t, d.who, id, d.wallet, page, d.cents)
		f.check(t, "deposit of "+d.who.name)
	}

	f.transfer(t, ana, uuid.NewString(), a, b, 12_000)
	f.check(t, "Ana to Bia")
	f.transfer(t, bia, uuid.NewString(), b, c, 5_000)
	f.check(t, "Bia to Caio")
	f.transfer(t, caio, uuid.NewString(), c, a, 700)
	f.check(t, "Caio to Ana")
	private := f.transfer(t, ana, uuid.NewString(), a, savings, 1_000)
	f.check(t, "Ana to herself")

	// Regra 4: a chave do crédito é o id do pedido. Usá-lo antes, em uma transferência, não pode impedir o crédito.
	pending, page := f.deposit(t, ana, a, 3_000)
	f.transfer(t, ana, pending.String(), a, b, 1_500)
	f.check(t, "transfer with the id of the deposit as its key")
	f.pay(t, ana, pending, a, page, 3_000)
	f.check(t, "credit of that deposit")

	after := f.now(t)
	refused := f.must(t, http.StatusUnprocessableEntity, caio, http.MethodPost, "/v1/transfers", uuid.NewString(), order(c, a, 90_000))
	if refused.Code != "insufficient_funds" {
		t.Errorf("got %s, want insufficient_funds", refused.raw)
	}
	f.moves = append(f.moves, move{"transfer", "rejected", refused.TransactionID, caio.id, 90_000, refused.TraceID, after, f.now(t)})
	f.check(t, "rejected transfer")

	duda := f.signUp(t, "Duda")
	f.people = append(f.people, duda)
	d := f.wallet(t, duda)
	id, page := f.deposit(t, duda, d, 200_000)
	f.pay(t, duda, id, d, page, 200_000)
	f.secondFactor(t, duda, d, b)
	f.check(t, "second factor")

	t.Run("notifications", func(t *testing.T) {
		// O leitor trata um evento por vez, na ordem: com o aviso deste, um a mais de qualquer anterior já estaria gravado.
		last := f.transfer(t, caio, uuid.NewString(), c, a, 100)
		eventually(t, 20*time.Second, "notification of the last event", func() bool {
			return slices.ContainsFunc(f.must(t, http.StatusOK, ana, http.MethodGet, "/v1/notifications", "", "").Items,
				func(n reply) bool { return n.TransactionID == last })
		})
		for who, want := range map[*customer][]string{
			ana:  {"deposit_credited", "deposit_credited", "transfer_received", "transfer_received"}, // a própria transferência não avisa
			bia:  {"deposit_credited", "transfer_received", "transfer_received", "transfer_received", "transfer_received"},
			caio: {"deposit_credited", "transfer_received"},                    // nem a recusada
			duda: {"deposit_credited", "security_changed", "security_changed"}, // ligou e desligou o segundo fator
		} {
			got := f.must(t, http.StatusOK, who, http.MethodGet, "/v1/notifications", "", "")
			kinds := []string{}
			for _, n := range got.Items {
				kinds = append(kinds, n.Kind)
			}
			slices.Sort(kinds)
			if !slices.Equal(kinds, want) || got.Unread != len(want) {
				t.Errorf("%s: got %v, %d unread; want %v", who.name, kinds, got.Unread, want)
			}
			f.must(t, http.StatusNoContent, who, http.MethodPost, "/v1/notifications/"+got.Items[0].ID.String()+"/read", "", "")
			if got = f.must(t, http.StatusOK, who, http.MethodGet, "/v1/notifications", "", ""); got.Unread != len(want)-1 {
				t.Errorf("%s: %d unread after reading one of %d", who.name, got.Unread, len(want))
			}
		}
	})

	t.Run("every transaction can be traced", f.traced)
	t.Run("ids of someone else", func(t *testing.T) {
		var notice uuid.UUID
		if err := f.owner.QueryRow(t.Context(), "SELECT id FROM notifications WHERE user_id = $1 AND read_at IS NULL LIMIT 1", ana.id).Scan(&notice); err != nil {
			t.Fatal(err)
		}
		f.foreign(t, caio, map[string]uuid.UUID{"wallet_id": savings, "deposit_id": pending, "transaction_id": private, "notification_id": notice})
		if n := count(t, f.owner, "SELECT count(*) FROM notifications WHERE id = $1 AND read_at IS NULL", notice); n != 1 {
			t.Error("Caio read the notification of Ana")
		}
	})
	t.Run("operations of the stage", func(t *testing.T) {
		f.implemented(t, caio)
		f.login(t, caio, "full")
	})
	t.Run("operations of the administrator", f.administrator)
	f.check(t, "at the end")
}

// traced confere a regra 7: autor, hora e trace_id de cada transação, e nenhuma além das esperadas.
func (f *flow) traced(t *testing.T) {
	if n := count(t, f.owner, "SELECT count(*) FROM transactions"); n != len(f.moves) {
		t.Errorf("%d transactions, want %d", n, len(f.moves))
	}
	seen := map[string]bool{forgedTrace: true, strings.Repeat("0", 32): true}
	for _, m := range f.moves {
		var got move
		var at time.Time
		var sameTrace bool
		// O mesmo trace no evento e, em um depósito, no pedido da pessoa.
		if err := f.owner.QueryRow(t.Context(), `SELECT type, status, id, initiated_by, amount_cents, trace_id, created_at,
			(SELECT count(*) = 1 AND bool_and(trace_id = t.trace_id) FROM outbox_events WHERE type = 'core.transaction.recorded.v1' AND data->>'id' = t.id::text)
			AND coalesce((SELECT trace_id = t.trace_id FROM deposits WHERE id = t.deposit_id), type <> 'deposit')
			FROM transactions t WHERE id = $1`, m.id).
			Scan(&got.kind, &got.status, &got.id, &got.author, &got.cents, &got.trace, &at, &sameTrace); err != nil {
			t.Fatalf("%s %s of %d: %v", m.status, m.kind, m.cents, err)
		}
		if got.kind != m.kind || got.status != m.status || got.author != m.author || got.cents != m.cents {
			t.Errorf("got %+v, want %+v", got, m)
		}
		if at.Before(m.after) || at.After(m.before) {
			t.Errorf("%s %s of %d at %v, want between %v and %v", m.status, m.kind, m.cents, at, m.after, m.before)
		}
		if seen[got.trace] || !sameTrace || m.trace != "" && got.trace != m.trace {
			t.Errorf("%s %s of %d: trace %q is forged, repeated or not the one of its event, answer or deposit request", m.status, m.kind, m.cents, got.trace)
		}
		seen[got.trace] = true
	}
}

// As operações da etapa 2, por contrato: continuam em 501.
var (
	laterForCustomers = map[string]bool{"lowerDailyLimit": true, "requestReversal": true, "listReversalRequests": true}
	laterForAdmins    = map[string]bool{
		"listCustomerTransactions": true, "listDeposits": true, "listReversalRequests": true, "approveReversal": true,
		"denyReversal": true, "listAlerts": true, "resolveAlert": true, "getSystemStatus": true,
	}
)

var parameter = regexp.MustCompile(`\{(\w+)\}`)

// foreign pede, como who, cada rota com {id} do contrato, com o id de outra pessoa e com um que não existe.
func (f *flow) foreign(t *testing.T, who *customer, ids map[string]uuid.UUID) {
	trace := regexp.MustCompile(`"trace_id":"\w+"`)
	for path, item := range f.contract.Paths.Map() {
		found := parameter.FindStringSubmatch(path)
		if found == nil {
			continue
		}
		id, known := ids[found[1]] // todos de Ana
		if !known {
			t.Errorf("%s: the test has no id of someone else for %s", path, found[0])
			continue
		}
		for method, operation := range item.Operations() {
			ask := func(id uuid.UUID) reply {
				return f.call(t, who, method, "/v1"+strings.Replace(path, found[0], id.String(), 1), uuid.NewString(), body(method))
			}
			if method == http.MethodGet { // sem isto, um 404 para todos passaria
				f.must(t, http.StatusOK, f.people[0], method, "/v1"+strings.Replace(path, found[0], id.String(), 1), "", "")
			}
			theirs, nobodys := ask(id), ask(uuid.New())
			want := http.StatusNotFound
			switch {
			case f.later[operation.OperationID]:
				want = http.StatusNotImplemented // a etapa 2 troca por 404 ao tirá-la da lista
			case operation.OperationID == "getRecipient":
				// A única que existe para achar a carteira de outro: diz o nome do dono e mais nada.
				var got map[string]any
				if err := json.Unmarshal([]byte(theirs.raw), &got); err != nil || theirs.status != http.StatusOK ||
					!maps.Equal(got, map[string]any{"wallet_id": id.String(), "display_name": "Ana"}) {
					t.Errorf("getRecipient: got %d %s, want only the wallet and the name", theirs.status, theirs.raw)
				}
				theirs = ask(uuid.MustParse("00000000-0000-0000-0000-000000000001")) // a conta do provedor não é de ninguém
			}
			if theirs.status != want || nobodys.status != want {
				t.Errorf("%s: got %d for someone else's and %d for nobody's, want %d", operation.OperationID, theirs.status, nobodys.status, want)
			}
			if one, other := trace.ReplaceAllString(theirs.raw, ""), trace.ReplaceAllString(nobodys.raw, ""); one != other {
				t.Errorf("%s tells one from the other: %s and %s", operation.OperationID, one, other)
			}
		}
	}
}

func body(method string) string {
	if method == http.MethodPost || method == http.MethodPut {
		return `{"reason":"engano","daily_limit_cents":1}`
	}
	return ""
}

// implemented chama todas as operações do contrato: só as da etapa 2 respondem 501. who sai no fim.
func (f *flow) implemented(t *testing.T, who *customer) {
	var last func()
	for path, item := range f.contract.Paths.Map() {
		for method, operation := range item.Operations() {
			name := operation.OperationID
			url := "/v1" + parameter.ReplaceAllString(path, uuid.NewString())
			for _, p := range operation.Parameters {
				if p.Value.In == "query" && p.Value.Required { // só o e-mail da busca de clientes
					url += "?" + p.Value.Name + "=ninguem@example.com"
				}
			}
			try := func() {
				r := f.call(t, who, method, url, uuid.NewString(), body(method))
				if (r.status == http.StatusNotImplemented) != f.later[name] {
					t.Errorf("%s: got %d %s; stage 2: %v", name, r.status, r.raw, f.later[name])
				}
				if r.status == http.StatusInternalServerError || r.status == http.StatusServiceUnavailable || r.Code == "unauthenticated" || r.Code == "invalid_request" {
					t.Errorf("%s: got %d %s, the operation was not reached or broke", name, r.status, r.raw)
				}
			}
			if name == "logout" {
				last = try
				continue
			}
			try()
		}
	}
	saved := maps.Clone(who.cookies)
	last()
	if r := f.call(t, &customer{name: who.name, cookies: saved}, http.MethodGet, "/v1/me", "", ""); r.status != http.StatusUnauthorized {
		t.Errorf("the session is still open after logout: %d", r.status)
	}
}
