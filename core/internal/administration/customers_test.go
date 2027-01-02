package administration_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"flowbank/core/internal/adminapi"
	adminserver "flowbank/core/internal/adminapi/server"
	"flowbank/core/internal/coretest"
	"flowbank/core/internal/session"
	"flowbank/core/internal/web"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/testkit"
)

const (
	notFindable = "Digite o e-mail completo, o id da pessoa ou o id da carteira."
	provider    = "00000000-0000-0000-0000-000000000001" // a conta do provedor
)

// world é o core-admin, com as camadas e o papel de verdade, sobre um banco.
type world struct {
	*testkit.PG
	handler http.Handler
	signIn  func(t *testing.T) (*coretest.Person, string) // um administrador novo e o token da sessão dele
}

func start(t *testing.T) *world {
	t.Helper()
	pg := testkit.Postgres(t, "core")
	pool := pg.Pool(t, db.Config{Role: "core_admin", MaxConns: 10})
	coretest.Keys(t)
	routes, err := adminserver.New(pool)
	if err != nil {
		t.Fatal(err)
	}
	return &world{PG: pg, handler: web.Handler("admin", routes, nil, pool), signIn: func(t *testing.T) (*coretest.Person, string) {
		t.Helper()
		admin := coretest.Admin(t, pg)
		var token string
		if err := db.InTx(t.Context(), pool, func(tx pgx.Tx) (err error) {
			token, err = session.Create(t.Context(), tx, admin.ID, 0, "admin", "full", true)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return admin, token
	}}
}

type answer struct {
	status int
	header http.Header
	raw    string
	Code   string              `json:"code"`
	Fields map[string]string   `json:"fields"`
	Items  []adminapi.Customer `json:"items"`
	adminapi.CustomerDetail
}

func (w *world) get(t *testing.T, token, path string) (a answer) {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1"+path, nil)
	if token != "" { // sem sessão, o pedido vai sem cookie
		r.AddCookie(&http.Cookie{Name: session.CookieName("admin"), Value: token}) //nolint:gosec // é o pedido do navegador
	}
	rec := httptest.NewRecorder()
	w.handler.ServeHTTP(rec, r)
	if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
		t.Fatalf("GET %s: %v in %q", path, err, rec.Body.String())
	}
	a.status, a.header, a.raw = rec.Code, rec.Header(), rec.Body.String()
	return a
}

func (w *world) find(t *testing.T, token, q string) answer {
	t.Helper()
	return w.get(t, token, "/customers?q="+url.QueryEscape(q))
}

func (w *world) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := w.Owner.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func (w *world) count(t *testing.T, sql string, args ...any) (n int) {
	t.Helper()
	if err := w.Owner.QueryRow(t.Context(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// ids devolve quem a busca achou; um status que não é 200 ou um items nulo falham o teste.
func (a answer) ids(t *testing.T) (ids []uuid.UUID) {
	t.Helper()
	if a.status != http.StatusOK || a.Items == nil {
		t.Fatalf("got %d %s, want 200 with a list", a.status, a.raw)
	}
	for _, c := range a.Items {
		ids = append(ids, c.Id)
	}
	return ids
}

// G1.
func TestFindCustomer(t *testing.T) {
	w := start(t)
	ana := coretest.Customer(t, w.PG)
	coretest.Customer(t, w.PG) // outro, que não pode vir junto
	wallet := coretest.Wallet(t, w.PG, ana.ID)
	_, rita := w.signIn(t)

	for name, q := range map[string]string{
		"email":     "  " + strings.ToUpper(ana.Email) + "  ",
		"person id": ana.ID.String(),
		"wallet id": wallet.String(),
	} {
		a := w.find(t, rita, q)
		if got := a.ids(t); !slices.Equal(got, []uuid.UUID{ana.ID}) {
			t.Errorf("by %s: got %s, want only %v", name, a.raw, ana.ID)
			continue
		}
		if c := a.Items[0]; c.Email != ana.Email || c.DisplayName != ana.Name || c.CreatedAt.IsZero() {
			t.Errorf("by %s: got %s", name, a.raw)
		}
	}
	if a := w.find(t, rita, "ninguem@example.com"); len(a.ids(t)) != 0 {
		t.Errorf("nobody: got %s", a.raw)
	}
}

// G2.
func TestUnusableText(t *testing.T) {
	w := start(t)
	_, rita := w.signIn(t)
	id := uuid.NewString() // só a forma de 36 caracteres é um id

	for q, message := range map[string]string{
		"ab":                            "Use de 3 a 254 caracteres.",
		"   a   ":                       "Use de 3 a 254 caracteres.",
		strings.Repeat("a", 255):        "Use de 3 a 254 caracteres.",
		"a\nb@example.com":              "Retire as quebras de linha e os caracteres especiais invisíveis.",
		"ana":                           notFindable,
		"ana@":                          notFindable,
		"a na@example.com":              notFindable,
		"12345678-1234":                 notFindable,
		"x" + id + "x":                  notFindable,
		"{" + id + "}":                  notFindable,
		"urn:uuid:" + id:                notFindable,
		strings.ReplaceAll(id, "-", ""): notFindable,
		"":                              "", // quem recusa é o código gerado, com a mensagem dele
	} {
		a := w.find(t, rita, q)
		if a.status != http.StatusUnprocessableEntity || a.Code != "validation_failed" || a.Fields["q"] == "" || message != "" && a.Fields["q"] != message {
			t.Errorf("%q: got %d %s, want 422 on q with %q", q, a.status, a.raw, message)
		}
	}
	if n := w.count(t, "SELECT count(*) FROM auth_counters"); n != 0 {
		t.Errorf("%d counters, want none: nothing was looked up", n)
	}
	if n := w.count(t, "SELECT count(*) FROM outbox_events WHERE data->>'action' = 'customer_viewed'"); n != 0 {
		t.Errorf("%d events, want none: nothing was looked up", n)
	}
}

// G3.
func TestOnlyCustomers(t *testing.T) {
	w := start(t)
	self, rita := w.signIn(t)
	other := coretest.Admin(t, w.PG)

	for _, q := range []string{other.Email, other.ID.String(), self.Email, self.ID.String(), provider, uuid.Nil.String()} {
		if a := w.find(t, rita, q); len(a.ids(t)) != 0 {
			t.Errorf("%s: got %s, want an empty list", q, a.raw)
		}
	}
	for _, id := range []string{other.ID.String(), self.ID.String(), provider, uuid.NewString()} {
		if a := w.get(t, rita, "/customers/"+id); a.status != http.StatusNotFound || a.Code != "not_found" {
			t.Errorf("profile of %s: got %d %s, want 404", id, a.status, a.raw)
		}
	}
	if a := w.get(t, rita, "/customers/ana"); a.status != http.StatusBadRequest || a.Code != "invalid_request" {
		t.Errorf("malformed id: got %d %s, want 400", a.status, a.raw)
	}
}

// G4.
func TestCustomerProfile(t *testing.T) {
	w := start(t)
	ana := coretest.Customer(t, w.PG, coretest.WithSecondFactor(time.Now().Add(-48*time.Hour)))
	bia := coretest.Customer(t, w.PG)
	_, rita := w.signIn(t)
	w.exec(t, "UPDATE users SET daily_limit_cents = 300000 WHERE id = $1", ana.ID)
	newer := coretest.Wallet(t, w.PG, ana.ID)
	coretest.Fund(t, w.PG, newer, 5_000)
	// Gravada depois e mais antiga pelo id: a ordem não é a de gravação.
	var older uuid.UUID
	if err := w.Owner.QueryRow(t.Context(), "INSERT INTO accounts (id, user_id, name) VALUES (uuidv7(interval '-1 hour'), $1, 'Reserva') RETURNING id", ana.ID).
		Scan(&older); err != nil {
		t.Fatal(err)
	}
	w.exec(t, "UPDATE accounts SET frozen_at = now() WHERE id = $1", older)
	// Só conta o de transferências de hoje: nem o de depósitos, nem o de ontem.
	w.exec(t, `INSERT INTO daily_usage (user_id, day, kind, used_cents)
		SELECT $1, (now() AT TIME ZONE 'America/Sao_Paulo')::date - ago, kind, cents
		  FROM (VALUES (0, 'transfer', 1234), (0, 'deposit', 999), (1, 'transfer', 777)) AS u (ago, kind, cents)`, ana.ID)

	a := w.get(t, rita, "/customers/"+ana.ID.String())
	if a.status != http.StatusOK {
		t.Fatalf("got %d %s", a.status, a.raw)
	}
	if c := a.Customer; c.Id != ana.ID || c.Email != ana.Email || c.DisplayName != ana.Name || c.CreatedAt.IsZero() {
		t.Errorf("customer: got %s", a.raw)
	}
	if !a.SecondFactorEnabled || a.DailyLimitCents != 300_000 || a.DailyUsedCents != 1234 {
		t.Errorf("second factor, limit and used today: got %s", a.raw)
	}
	if len(a.Wallets) != 2 {
		t.Fatalf("wallets: got %s", a.raw)
	}
	if first := a.Wallets[0]; first.Id != older || first.Name != "Reserva" || first.BalanceCents != 0 || first.FrozenAt == nil {
		t.Errorf("the older wallet, frozen: got %s", a.raw)
	}
	if second := a.Wallets[1]; second.Id != newer || second.Name != "Carteira" || second.BalanceCents != 5_000 || second.FrozenAt != nil {
		t.Errorf("the newer wallet: got %s", a.raw)
	}

	a = w.get(t, rita, "/customers/"+bia.ID.String())
	if a.status != http.StatusOK || a.SecondFactorEnabled || a.DailyLimitCents != 500_000 || a.DailyUsedCents != 0 ||
		!strings.Contains(a.raw, `"wallets":[]`) {
		t.Errorf("a customer with nothing: got %d %s", a.status, a.raw)
	}
}

// G5.
func TestLookupLimit(t *testing.T) {
	w := start(t)
	ana := coretest.Customer(t, w.PG)
	_, rita := w.signIn(t)
	_, caio := w.signIn(t)
	// Busca e ficha somam no mesmo limite, com ou sem resultado.
	lookups := []struct {
		path   string
		status int
	}{
		{"/customers?q=" + url.QueryEscape(ana.Email), http.StatusOK},
		{"/customers?q=ninguem@example.com", http.StatusOK},
		{"/customers/" + ana.ID.String(), http.StatusOK},
		{"/customers/" + uuid.NewString(), http.StatusNotFound},
	}
	for i := range 60 {
		l := lookups[i%len(lookups)]
		if a := w.get(t, rita, l.path); a.status != l.status {
			t.Fatalf("lookup %d: got %d %s, want %d", i+1, a.status, a.raw, l.status)
		}
	}
	for _, l := range lookups {
		if a := w.get(t, rita, l.path); a.status != http.StatusTooManyRequests || a.Code != "rate_limited" || a.header.Get("Retry-After") == "" {
			t.Errorf("past the limit: %s: got %d %v %s", l.path, a.status, a.header, a.raw)
		}
	}
	if n := w.count(t, "SELECT count(*) FROM outbox_events WHERE data->>'action' = 'customer_viewed'"); n != 60 {
		t.Errorf("%d events, want 60: a refused lookup leaves none", n)
	}
	if a := w.find(t, caio, ana.Email); len(a.ids(t)) != 1 {
		t.Errorf("another administrator: got %s", a.raw)
	}
}

// G6.
func TestLookupEvents(t *testing.T) {
	w := start(t)
	ana := coretest.Customer(t, w.PG)
	wallet := coretest.Wallet(t, w.PG, ana.ID)
	rita, token := w.signIn(t)

	w.find(t, token, wallet.String())
	w.find(t, token, "ninguem@example.com")
	w.find(t, token, rita.Email)
	w.get(t, token, "/customers/"+ana.ID.String())
	w.get(t, token, "/customers/"+uuid.NewString())
	w.get(t, token, "/customers/"+rita.ID.String())

	rows, _ := w.Owner.Query(t.Context(), `SELECT coalesce(data->>'subject_user_id', 'nobody') || ' ' || (data->'details')::text
		FROM outbox_events WHERE data->>'action' = 'customer_viewed' ORDER BY id`) // seq só existe depois de publicado
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	search, profile := `{"view": "search"}`, `{"view": "profile"}`
	want := []string{
		ana.ID.String() + " " + search, "nobody " + search, "nobody " + search,
		ana.ID.String() + " " + profile, "nobody " + profile, "nobody " + profile,
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	// O autor é o administrador, e não há mais campo nenhum: o texto buscado não vai.
	if n := w.count(t, `SELECT count(*) FROM outbox_events WHERE data->>'action' = 'customer_viewed' AND data->>'actor_user_id' = $1
		AND data - ARRAY['action', 'actor_user_id', 'subject_user_id', 'process', 'details'] = '{}'`, rita.ID.String()); n != len(want) {
		t.Errorf("%d events by the administrator with only these fields, want %d", n, len(want))
	}
}

// G7.
func TestNoEventNoData(t *testing.T) {
	w := start(t)
	ana := coretest.Customer(t, w.PG)
	wallet := coretest.Wallet(t, w.PG, ana.ID)
	admin, rita := w.signIn(t)
	w.exec(t, `CREATE FUNCTION refuse_view() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused'; END $$;
		CREATE TRIGGER refuse_view BEFORE INSERT ON outbox_events FOR EACH ROW
			WHEN (NEW.data->>'action' = 'customer_viewed') EXECUTE FUNCTION refuse_view()`)

	for _, path := range []string{
		"/customers?q=" + url.QueryEscape(ana.Email), "/customers?q=ninguem@example.com",
		"/customers/" + ana.ID.String(), "/customers/" + uuid.NewString(),
	} {
		a := w.get(t, rita, path)
		if a.status != http.StatusInternalServerError {
			t.Errorf("%s: got %d %s, want 500", path, a.status, a.raw)
		}
		for _, secret := range []string{ana.ID.String(), ana.Email, ana.Name, wallet.String()} {
			if strings.Contains(a.raw, secret) {
				t.Errorf("%s: %q left without an event: %s", path, secret, a.raw)
			}
		}
	}
	// A contagem é da mesma transação do evento: se ele não entra, ela também não.
	if n := w.count(t, "SELECT count(*) FROM auth_counters WHERE bucket LIKE '%:' || $1", admin.ID.String()); n != 0 {
		t.Errorf("%d counters, want none: the count outlived its event", n)
	}
}

func TestLookupDenied(t *testing.T) {
	w := start(t)
	ana := coretest.Customer(t, w.PG)
	wallet := coretest.Wallet(t, w.PG, ana.ID)
	admin, full := w.signIn(t)
	// Pelo dono do banco, porque o papel do admin não cria sessão de cliente.
	open := func(who uuid.UUID, audience, stage string) (token string) {
		if err := db.InTx(t.Context(), w.Owner, func(tx pgx.Tx) (err error) {
			token, err = session.Create(t.Context(), tx, who, 0, audience, stage, false)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return token
	}
	paths := []string{"/customers?q=" + url.QueryEscape(ana.Email), "/customers/" + ana.ID.String()}

	for name, token := range map[string]string{
		"no session": "",
		// O token vai no cookie do admin: no cookie do cliente, seria o mesmo que não ter sessão.
		"customer session":    open(ana.ID, "app", "full"),
		"admin password only": open(admin.ID, "admin", "password"),
	} {
		for _, path := range paths {
			a := w.get(t, token, path)
			if a.status != http.StatusUnauthorized || a.Code != "unauthenticated" {
				t.Errorf("%s: %s: got %d %s, want 401", name, path, a.status, a.raw)
			}
			for _, secret := range []string{ana.ID.String(), ana.Email, ana.Name, wallet.String()} {
				if strings.Contains(a.raw, secret) {
					t.Errorf("%s: %s: %q left: %s", name, path, secret, a.raw)
				}
			}
		}
	}
	if n := w.count(t, "SELECT count(*) FROM auth_counters WHERE bucket LIKE 'customer_lookup:%'"); n != 0 {
		t.Errorf("%d lookup counters, want none", n)
	}
	if n := w.count(t, "SELECT count(*) FROM outbox_events WHERE data->>'action' = 'customer_viewed'"); n != 0 {
		t.Errorf("%d events, want none", n)
	}
	// A autenticação vem antes da rota, então um caminho errado também daria 401: com a sessão completa, os dois atendem.
	for _, path := range paths {
		if a := w.get(t, full, path); a.status != http.StatusOK || !strings.Contains(a.raw, ana.Email) {
			t.Errorf("full session: %s: got %d %s", path, a.status, a.raw)
		}
	}
}
