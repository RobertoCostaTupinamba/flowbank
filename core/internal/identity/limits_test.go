package identity_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"flowbank/core/internal/coretest"
	"flowbank/core/internal/identity/credential"
	"flowbank/pkg/platform/secrets"
)

// signedBrowser refaz o cookie pela especificação, sem usar o código do produto.
func signedBrowser(t *testing.T, key, audience string, id any, epoch int, issued time.Time) string {
	t.Helper()
	secret, err := secrets.Read(key)
	must(t, err)
	mac := hmac.New(sha256.New, secret)
	_, _ = fmt.Fprintf(mac, "flowbank-browser-v1\n%s\n%v\n%d\n%d", audience, id, epoch, issued.Unix())
	return fmt.Sprintf("v1.%v.%d.%d.%s", id, epoch, issued.Unix(), base64.RawURLEncoding.EncodeToString(mac.Sum(nil)))
}

// people cria n clientes com a mesma senha, sem calcular um hash para cada um.
func (w *world) people(t *testing.T, name, password string, n int) (emails []string) {
	t.Helper()
	slot, err := credential.AcquireSlot(t.Context())
	must(t, err)
	defer slot.Release()
	hash, err := slot.Hash(password)
	must(t, err)
	for i := range n {
		emails = append(emails, fmt.Sprintf("%s%d@example.com", name, i))
	}
	w.exec(t, "INSERT INTO users (email, display_name, password_hash) SELECT unnest($1::text[]), 'Pessoa', $2", emails, hash)
	return emails
}

// fillIP põe o endereço no limite de login por IP.
func (w *world) fillIP(t *testing.T, audience, ip string) {
	t.Helper()
	w.exec(t, `INSERT INTO auth_counters (audience, bucket, failures) VALUES ($1, 'login_ip:' || $2, 30)
		ON CONFLICT (audience, bucket) DO UPDATE SET failures = 30, window_started_at = now()`, audience, ip)
}

func count(answers []answer, status int, code string) (n int) {
	for _, a := range answers {
		if a.status == status && a.code == code {
			n++
		}
	}
	return n
}

func TestLimits(t *testing.T) {
	w := start(t)

	t.Run("known browser", func(t *testing.T) {
		const ip = "10.6.0.1"
		a, b := coretest.Customer(t, w.PG), coretest.Customer(t, w.PG)
		first, second := w.browser(t, "app", ip), w.browser(t, "app", ip)
		first.login(t, a.Email, a.Password).want(t, 200, "")
		second.login(t, b.Email, b.Password).want(t, 200, "")
		own := first.cookie("flowbank_app_browser")
		parts := strings.Split(own, ".")
		if len(parts) != 5 {
			t.Fatalf("cookie %q", own)
		}
		changed := func(i int, value string) string {
			p := append([]string(nil), parts...)
			p[i] = value
			return strings.Join(p, ".")
		}
		sign := func(age time.Duration) string {
			return signedBrowser(t, "browser_key_app", "app", a.ID, 0, time.Now().Add(-age))
		}
		w.exec(t, "DELETE FROM auth_counters")
		w.fillIP(t, "app", ip)
		const month = 30 * 24 * time.Hour
		for name, tc := range map[string]struct {
			cookie string
			known  bool
		}{
			"its own":                        {own, true},
			"by the specification":           {sign(0), true},
			"almost 30 days old":             {sign(month - time.Minute), true},
			"none":                           {"", false},
			"of another person":              {second.cookie("flowbank_app_browser"), false},
			"id changed":                     {strings.Replace(second.cookie("flowbank_app_browser"), b.ID.String(), a.ID.String(), 1), false},
			"counter changed":                {changed(2, "1"), false},
			"date changed":                   {changed(3, parts[3]+"0"), false},
			"signature changed":              {changed(4, strings.Repeat("A", 43)), false},
			"no signature":                   {changed(4, ""), false},
			"another version":                {changed(0, "v2"), false},
			"a sixth part":                   {own + ".x", false},
			"only four parts":                {strings.Join(parts[:4], "."), false},
			"in the future":                  {sign(-time.Minute), false},
			"30 days old":                    {sign(month), false},
			"another counter, signed":        {signedBrowser(t, "browser_key_app", "app", a.ID, 1, time.Now()), false},
			"id in capitals, signed":         {signedBrowser(t, "browser_key_app", "app", strings.ToUpper(a.ID.String()), 0, time.Now()), false},
			"for the other audience":         {signedBrowser(t, "browser_key_app", "admin", a.ID, 0, time.Now()), false},
			"signed by the other process":    {signedBrowser(t, "browser_key_admin", "admin", a.ID, 0, time.Now()), false},
			"with the key of the other side": {signedBrowser(t, "browser_key_admin", "app", a.ID, 0, time.Now()), false},
			"broken escape":                  {"%zz", false},
			"list":                           {"a,b", false},
		} {
			x := w.browser(t, "app", ip)
			if tc.cookie != "" {
				x.set("flowbank_app_browser", tc.cookie)
			}
			status, code := 429, "rate_limited"
			if tc.known {
				status, code = 200, ""
			}
			if got := x.login(t, a.Email, a.Password); got.status != status || got.code != code {
				t.Errorf("%s: got %d %s, want %d", name, got.status, got.raw, status)
			}
			if tc.known { // só o cookie não basta
				if got := x.login(t, a.Email, "senha errada"); got.status != 401 || got.code != "invalid_credentials" {
					t.Errorf("%s, wrong password: got %d %s, want 401", name, got.status, got.raw)
				}
			}
		}
		// Fora do limite, um cookie ruim é como nenhum.
		for _, value := range []string{"%zz", "a,b", "v1...."} {
			x := w.browser(t, "app", "10.6.0.2")
			x.set("flowbank_app_browser", value)
			x.login(t, a.Email, a.Password).want(t, 200, "")
		}
		if n := w.failures(t, ip); n != 30 {
			t.Errorf("a known browser changed the counter by IP to %d", n)
		}
	})

	t.Run("a browser stops being known", func(t *testing.T) {
		const ip = "10.6.0.3"
		for name, change := range map[string]func(t *testing.T, b *browser, p *coretest.Person) (password string){
			"the password changed": func(t *testing.T, b *browser, p *coretest.Person) string {
				b.changePassword(t, p.Password, anotherPassword).want(t, 204, "")
				return anotherPassword
			},
			"the other sessions ended": func(t *testing.T, b *browser, p *coretest.Person) string {
				b.do(t, http.MethodDelete, "/sessions/others", nil).want(t, 204, "")
				return p.Password
			},
		} {
			w.exec(t, "DELETE FROM auth_counters")
			p := coretest.Customer(t, w.PG)
			b, other := w.browser(t, "app", ip), w.browser(t, "app", ip)
			b.login(t, p.Email, p.Password).want(t, 200, "")
			other.login(t, p.Email, p.Password).want(t, 200, "")
			password := change(t, b, p)
			w.fillIP(t, "app", ip)
			if got := other.login(t, p.Email, password); got.status != 429 {
				t.Errorf("%s: the other browser got %d, want 429", name, got.status)
			}
			if got := b.login(t, p.Email, password); got.status != 200 {
				t.Errorf("%s: this browser got %d, want 200", name, got.status)
			}
		}
	})

	t.Run("known browser of an administrator", func(t *testing.T) {
		const ip = "10.6.0.4"
		p := coretest.Admin(t, w.PG)
		w.fillIP(t, "admin", ip)
		for value, want := range map[string]int{
			signedBrowser(t, "browser_key_admin", "admin", p.ID, 0, time.Now()): 200,
			signedBrowser(t, "browser_key_app", "app", p.ID, 0, time.Now()):     429,
		} {
			x := w.browser(t, "admin", ip)
			x.set("flowbank_admin_browser", value)
			if got := x.login(t, p.Email, p.Password); got.status != want {
				t.Errorf("%s: got %d, want %d", value, got.status, want)
			}
		}
	})

	t.Run("50 simultaneous guesses, 5 checked", func(t *testing.T) {
		for _, known := range []bool{false, true} {
			w.exec(t, "DELETE FROM auth_counters")
			p := coretest.Customer(t, w.PG)
			b := w.browser(t, "app", "10.6.1.1")
			if known {
				b.login(t, p.Email, p.Password).want(t, 200, "")
			}
			answers := make([]answer, 50)
			together(50, func(i int) { answers[i] = b.login(t, p.Email, fmt.Sprint("palpite ", i)) })
			if checked, refused := count(answers, 401, "invalid_credentials"), count(answers, 429, "rate_limited"); checked != 5 || refused != 45 {
				t.Errorf("known=%v: %d checked and %d refused, want 5 and 45", known, checked, refused)
			}
			if n := w.events(t, "login_failed", p.ID); n != 5 {
				t.Errorf("known=%v: %d login_failed events, want 5", known, n)
			}
			b.login(t, p.Email, p.Password).want(t, 429, "rate_limited") // nem a senha certa
		}
	})

	t.Run("one password in 297 accounts, 30 checked", func(t *testing.T) {
		const ip = "10.6.1.2"
		w.exec(t, "DELETE FROM auth_counters")
		p := coretest.Customer(t, w.PG)
		known := w.browser(t, "app", ip)
		known.login(t, p.Email, p.Password).want(t, 200, "")
		emails := w.people(t, "spray", anotherPassword, 297)
		answers := make([]answer, len(emails)+2)
		together(len(answers), func(i int) {
			switch i {
			case len(emails): // no meio disso
				for range 5 {
					time.Sleep(50 * time.Millisecond)
					answers[i] = known.login(t, p.Email, p.Password)
				}
			case len(emails) + 1: // de um navegador novo, quando já passou do limite
				for n := 0; n < 30; n = one[int](t, w, "SELECT coalesce(sum(failures), 0) FROM auth_counters WHERE bucket = 'login_ip:' || $1", ip) {
					time.Sleep(5 * time.Millisecond)
				}
				answers[i] = w.browser(t, "app", ip).login(t, p.Email, p.Password)
			default:
				answers[i] = w.browser(t, "app", ip).login(t, emails[i], "a senha de sempre")
			}
		})
		if checked, refused := count(answers[:297], 401, "invalid_credentials"), count(answers[:297], 429, "rate_limited"); checked != 30 || refused != 267 {
			t.Errorf("%d checked and %d refused, want 30 and 267", checked, refused)
		}
		answers[297].want(t, 200, "")
		answers[298].want(t, 429, "rate_limited")
	})

	t.Run("100 right passwords at once from new browsers", func(t *testing.T) {
		w.exec(t, "DELETE FROM auth_counters")
		emails := w.people(t, "crowd", anotherPassword, 100)
		answers := make([]answer, len(emails))
		together(len(emails), func(i int) { answers[i] = w.browser(t, "app", "10.6.1.3").login(t, emails[i], anotherPassword) })
		if in := count(answers, 200, ""); in != 100 {
			t.Errorf("%d of 100 got in", in)
		}
		if n := w.failures(t, "10.6.1.3"); n != 0 {
			t.Errorf("%d attempts still counted", n)
		}
	})

	t.Run("a slow database does not turn right passwords into refusals", func(t *testing.T) {
		const ip = "10.6.1.6"
		emails := w.people(t, "slow", anotherPassword, 40)
		tx, err := w.Owner.Begin(t.Context())
		must(t, err)
		_, err = tx.Exec(t.Context(), "LOCK TABLE outbox_events IN SHARE MODE") // ninguém passa da gravação da sessão
		must(t, err)
		most := make(chan int, 1)
		go func() { // os defer valem também quando waitForLocks desiste: sem eles, o teste travaria em vez de falhar
			defer close(most)
			defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
			w.waitForLocks(t, 4)
			time.Sleep(500 * time.Millisecond) // tempo para outros somarem, se pudessem
			most <- w.failures(t, ip)
		}()
		answers := make([]answer, len(emails))
		together(len(emails), func(i int) { answers[i] = w.browser(t, "app", ip).login(t, emails[i], anotherPassword) })
		if n := <-most; n != 4 {
			t.Errorf("%d attempts counted at once, want 4, one for each slot", n)
		}
		if in := count(answers, 200, ""); in != len(emails) {
			t.Errorf("%d of %d got in", in, len(emails))
		}
	})

	t.Run("at the limit, with the 4 slots taken", func(t *testing.T) {
		const ip = "10.6.1.4"
		w.exec(t, "DELETE FROM auth_counters")
		p := coretest.Customer(t, w.PG)
		var slots []*credential.Slot
		for range 4 {
			slot, err := credential.AcquireSlot(t.Context())
			must(t, err)
			slots = append(slots, slot)
		}
		waiting := make(chan answer, 1)
		go func() { waiting <- w.browser(t, "app", "10.6.1.5").login(t, p.Email, p.Password) }()

		w.exec(t, "INSERT INTO auth_counters (audience, bucket, failures) VALUES ('app', 'login_ip_email:' || $1, 5)", ip+" "+p.Email)
		began := time.Now()
		w.browser(t, "app", ip).login(t, p.Email, p.Password).want(t, 429, "rate_limited")
		w.exec(t, "DELETE FROM auth_counters")
		w.fillIP(t, "app", ip)
		w.browser(t, "app", ip).login(t, p.Email, p.Password).want(t, 429, "rate_limited")
		if took := time.Since(began); took > time.Second {
			t.Errorf("the refusals took %v", took)
		}
		select {
		case a := <-waiting:
			t.Errorf("a login finished without a slot: %d", a.status)
		default:
		}
		for _, slot := range slots {
			slot.Release()
		}
		(<-waiting).want(t, 200, "")
	})
}

func median(d []time.Duration) time.Duration {
	slices.Sort(d)
	return (d[len(d)/2-1] + d[len(d)/2]) / 2
}

// Quem não tem conta não pode ser distinguido pelo tempo. São 200 tentativas de cada, alternadas, para que uma máquina
// ocupada atrase as duas do mesmo jeito, em 4 filas, uma por vaga de cálculo: nenhuma espera a outra.
func TestSameTimeForAnUnknownEmail(t *testing.T) {
	w := start(t)
	emails := w.people(t, "real", anotherPassword, 10)
	var mu sync.Mutex
	var took [2][]time.Duration
	bodies := map[string]bool{}
	together(4, func(lane int) {
		ip := fmt.Sprintf("10.6.2.%d", lane)
		b := w.browser(t, "app", ip)
		for i := range 100 {
			if i%20 == 0 {
				w.exec(t, "DELETE FROM auth_counters WHERE bucket LIKE '%:' || $1 || '%'", ip)
			}
			email := emails[i/2%10]
			if i%2 == 1 {
				email = "un" + email
			}
			began := time.Now()
			a := b.login(t, email, "senha errada")
			elapsed := time.Since(began)
			a.want(t, 401, "invalid_credentials")
			delete(a.body, "trace_id")
			mu.Lock()
			took[i%2] = append(took[i%2], elapsed)
			bodies[fmt.Sprint(a.body)] = true
			mu.Unlock()
		}
	})
	if len(took[0]) != 200 || len(took[1]) != 200 {
		t.Fatalf("%d and %d samples", len(took[0]), len(took[1]))
	}
	known, unknown := median(took[0]), median(took[1])
	t.Logf("known %v, unknown %v", known, unknown)
	if diff := (known - unknown).Abs(); diff*10 >= min(known, unknown) {
		t.Errorf("medians %v and %v differ by 10%% or more", known, unknown)
	}
	if len(bodies) != 1 {
		t.Errorf("different answers: %v", bodies)
	}
	if n := w.events(t, "login_failed", uuid.Nil); n != 200 {
		t.Errorf("%d events without an account, want 200", n)
	}
}
