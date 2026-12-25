package identity_test

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"flowbank/core/internal/appapi"
	"flowbank/core/internal/coretest"
	"flowbank/core/internal/identity"
	"flowbank/core/internal/session"
)

func wantCookies(t *testing.T, a answer, names ...string) {
	t.Helper()
	if len(a.cookies) != len(names) || len(a.header["Set-Cookie"]) != len(names) {
		t.Errorf("got the cookies %v, want %v", a.header["Set-Cookie"], names)
	}
	for _, name := range names {
		c := a.cookies[name]
		if c == nil {
			t.Errorf("no cookie %s", name)
			continue
		}
		path, age := "/", 0
		if strings.HasSuffix(name, "_browser") {
			path, age = "/v1/sessions", 30*24*60*60
		}
		if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != path || c.MaxAge != age || c.Domain != "" || c.Value == "" {
			t.Errorf("cookie %v", c)
		}
	}
}

func TestAccounts(t *testing.T) {
	w := start(t)

	t.Run("sign up", func(t *testing.T) {
		b := w.browser(t, "app", "10.1.0.1")
		a := b.do(t, http.MethodPost, "/users", fields{"email": "  Ana.Souza@Example.com ", "display_name": " Ana 🙂 ", "password": anotherPassword, "role": "admin"}).want(t, 201, "")
		wantCookies(t, a, "flowbank_app", "flowbank_app_browser")
		id, err := uuid.Parse(a.body["id"].(string)) //nolint:errcheck // um id de outro tipo derruba o teste
		must(t, err)
		for name, want := range map[string]any{"email": "ana.souza@example.com", "display_name": "Ana 🙂", "second_factor_enabled": false,
			"second_factor_trusted_at": nil, "recovery_codes_left": 0.0, "daily_limit_cents": 500000.0, "daily_used_cents": 0.0, "step_up_above_cents": 100000.0} {
			if got, there := a.body[name]; !there || got != want {
				t.Errorf("%s = %v, want %v", name, got, want)
			}
		}
		if role := one[string](t, w, "SELECT role FROM users WHERE id = $1", id); role != "customer" {
			t.Errorf("role %s", role)
		}
		if n := w.events(t, "signed_up", id); n != 1 {
			t.Errorf("%d signed_up events, want 1", n)
		}
		if again := b.do(t, http.MethodGet, "/me", nil).want(t, 200, ""); again.raw != a.raw {
			t.Errorf("GET /me: %s, want %s", again.raw, a.raw)
		}
		w.browser(t, "app", "10.1.0.1").login(t, "ana.souza@example.com", anotherPassword).want(t, 200, "")
	})

	t.Run("sign up refuses", func(t *testing.T) {
		b := w.browser(t, "app", "10.1.0.2")
		good := func(name string, value any) fields {
			f := fields{"email": "bia@example.com", "display_name": "Bia", "password": anotherPassword}
			f[name] = value
			return f
		}
		for name, tc := range map[string]struct {
			body  fields
			wrong []string
		}{
			"everything missing": {fields{}, []string{"email", "display_name", "password"}},
			"no at sign":         {good("email", "bia"), []string{"email"}},
			"two at signs":       {good("email", "bia@a@b"), []string{"email"}},
			"nothing before":     {good("email", "@example.com"), []string{"email"}},
			"nothing after":      {good("email", "bia@"), []string{"email"}},
			"space inside":       {good("email", "bia lima@example.com"), []string{"email"}},
			"control in e-mail":  {good("email", "bia\x00@example.com"), []string{"email"}},
			"long e-mail":        {good("email", strings.Repeat("a", 243)+"@example.com"), []string{"email"}},
			"blank name":         {good("display_name", "   "), []string{"display_name"}},
			"long name":          {good("display_name", strings.Repeat("🙂", 81)), []string{"display_name"}},
			"control in name":    {good("display_name", "Bia\nLima"), []string{"display_name"}},
			"short password":     {good("password", "12345678901"), []string{"password"}},
			"common password":    {good("password", "1234567890123"), []string{"password"}},
			"name of the bank":   {good("password", "meu FlowBank querido"), []string{"password"}},
			"e-mail in password": {good("password", "xx BIA@example.com xx"), []string{"password"}},
			"null":               {good("email", nil), []string{"email"}},
			"wrong type":         {good("email", 5), []string{"email"}},
		} {
			w.exec(t, "DELETE FROM auth_counters")
			a := b.do(t, http.MethodPost, "/users", tc.body)
			a.want(t, 422, "validation_failed")
			if len(a.fields) != len(tc.wrong) {
				t.Errorf("%s: fields %v, want %v", name, a.fields, tc.wrong)
			}
			for _, field := range tc.wrong {
				if a.fields[field] == nil {
					t.Errorf("%s: no message for %s: %v", name, field, a.fields)
				}
			}
			if strings.Contains(a.raw, "não pode conter o e-mail") != (name == "e-mail in password") {
				t.Errorf("%s: %s", name, a.raw)
			}
		}
		if n := one[int](t, w, "SELECT count(*) FROM users WHERE email LIKE 'bia%'"); n != 0 {
			t.Errorf("%d accounts created", n)
		}
	})

	t.Run("a taken e-mail", func(t *testing.T) {
		taken := coretest.Customer(t, w.PG)
		for _, email := range []string{taken.Email, strings.ToUpper(taken.Email), coretest.Admin(t, w.PG).Email} {
			b := w.browser(t, "app", "10.1.0.4")
			a := b.do(t, http.MethodPost, "/users", fields{"email": email, "display_name": "X", "password": anotherPassword}).want(t, 409, "email_taken")
			if a.body["title"] != "Este e-mail já tem conta. Se você acabou de se cadastrar, entre com ela." {
				t.Errorf("title %v", a.body["title"])
			}
		}
	})

	t.Run("30 sign ups a minute from an address", func(t *testing.T) {
		b := w.browser(t, "app", "10.1.0.5")
		for range 30 {
			b.do(t, http.MethodPost, "/users", fields{}).want(t, 422, "validation_failed")
		}
		b.do(t, http.MethodPost, "/users", fields{"email": "late@example.com", "display_name": "X", "password": anotherPassword}).want(t, 429, "rate_limited")
	})

	t.Run("log in", func(t *testing.T) {
		p := coretest.Customer(t, w.PG)
		b := w.browser(t, "app", "10.2.0.1")
		a := b.login(t, " "+strings.ToUpper(p.Email), p.Password).want(t, 200, "")
		wantCookies(t, a, "flowbank_app", "flowbank_app_browser")
		if a.body["stage"] != "full" || !b.alive(t) {
			t.Errorf("stage %v", a.body["stage"])
		}
		if n := w.failures(t, "10.2.0.1") + w.failures(t, "10.2.0.1 "+p.Email); n != 0 {
			t.Errorf("%d attempts still counted after the right password", n)
		}
		if n := w.events(t, "login_succeeded", p.ID); n != 1 {
			t.Errorf("%d login_succeeded events, want 1", n)
		}
	})

	t.Run("the database refuses the COMMIT of a log in", func(t *testing.T) {
		for refusals, in := range map[int]bool{1: true, 3: false} {
			t.Run(fmt.Sprint(refusals), func(t *testing.T) {
				p, b := coretest.Customer(t, w.PG), w.browser(t, "app", "10.2.0.7")
				w.refuseCommits(t, refusals)
				a, rows := b.login(t, p.Email, p.Password), 0
				if in {
					wantCookies(t, a.want(t, 200, ""), "flowbank_app", "flowbank_app_browser")
					rows = 1
				} else {
					a.want(t, 503, "temporarily_unavailable")
				}
				if sessions, events := w.sessions(t, p.ID), w.events(t, "login_succeeded", p.ID); sessions != rows || events != rows || b.alive(t) != in {
					t.Errorf("%d sessions and %d events, want %d of each", sessions, events, rows)
				}
			})
		}
	})

	t.Run("the second factor keeps the session incomplete", func(t *testing.T) {
		for audience, p := range map[string]*coretest.Person{
			"app": coretest.Customer(t, w.PG, coretest.WithSecondFactor(time.Now().Add(-time.Hour))), "admin": coretest.Admin(t, w.PG)} {
			b := w.browser(t, audience, "10.2.0.2")
			a := b.login(t, p.Email, p.Password).want(t, 200, "")
			wantCookies(t, a, "flowbank_"+audience)
			if stage := one[string](t, w, "SELECT stage FROM sessions WHERE user_id = $1", p.ID); a.body["stage"] != "second_factor" || stage != "password" {
				t.Errorf("%s: stage %v, and %s in the database", audience, a.body["stage"], stage)
			}
			b.do(t, http.MethodGet, "/me", nil).want(t, 401, "unauthenticated")
			b.changePassword(t, p.Password, anotherPassword).want(t, 401, "unauthenticated")
			if n := w.events(t, "login_succeeded", p.ID); n != 0 {
				t.Errorf("%s: the login was recorded as complete", audience)
			}
			b.do(t, http.MethodDelete, "/sessions/current", nil).want(t, 204, "")
		}
	})

	t.Run("an administrator without the second factor never gets in", func(t *testing.T) {
		p := coretest.Admin(t, w.PG)
		w.exec(t, "DELETE FROM second_factors WHERE user_id = $1", p.ID)
		if a := w.browser(t, "admin", "10.2.0.3").login(t, p.Email, p.Password).want(t, 200, ""); a.body["stage"] != "second_factor" {
			t.Errorf("stage %v", a.body["stage"])
		}
	})

	t.Run("a second factor that was never confirmed does not count", func(t *testing.T) {
		p := coretest.Customer(t, w.PG)
		w.exec(t, "INSERT INTO second_factors (user_id, pending_ciphertext, pending_expires_at) VALUES ($1, 'x', now() + interval '10 minutes')", p.ID)
		b := w.browser(t, "app", "10.2.0.4")
		if a := b.login(t, p.Email, p.Password).want(t, 200, ""); a.body["stage"] != "full" {
			t.Errorf("stage %v", a.body["stage"])
		}
		if me := b.do(t, http.MethodGet, "/me", nil); me.body["second_factor_enabled"] != false || me.body["second_factor_trusted_at"] != nil {
			t.Errorf("GET /me: %s", me.raw)
		}
	})

	t.Run("wrong e-mail and wrong password look the same", func(t *testing.T) {
		customer, admin, removed := coretest.Customer(t, w.PG), coretest.Admin(t, w.PG), coretest.Admin(t, w.PG)
		w.exec(t, "SELECT remove_admin($1)", removed.ID)
		bodies := map[string]bool{}
		for i, tc := range []struct {
			audience, email, password string
			subject                   uuid.UUID
		}{
			{"app", customer.Email, customer.Password + "x", customer.ID},
			{"app", "nobody@example.com", customer.Password, uuid.Nil},
			{"app", admin.Email, admin.Password, uuid.Nil},
			{"admin", customer.Email, customer.Password, uuid.Nil},
			{"admin", admin.Email, admin.Password + "x", admin.ID},
			{"admin", removed.Email, removed.Password, uuid.Nil},
		} {
			before := w.events(t, "login_failed", tc.subject)
			a := w.browser(t, tc.audience, "10.2.0.5").login(t, tc.email, tc.password).want(t, 401, "invalid_credentials")
			delete(a.body, "trace_id")
			bodies[fmt.Sprint(a.body)] = true
			if n := w.events(t, "login_failed", tc.subject) - before; n != 1 {
				t.Errorf("%d: %d login_failed events, want 1", i, n)
			}
			if tc.subject != uuid.Nil && w.actors(t, "login_failed", tc.subject) != "" {
				t.Errorf("%d: the event says who tried, and nobody knows", i)
			}
			if n := w.failures(t, "10.2.0.5 "+tc.email); n == 0 {
				t.Errorf("%d: the attempt was not counted", i)
			}
		}
		if len(bodies) != 1 {
			t.Errorf("different answers: %v", bodies)
		}
	})

	t.Run("log in without the fields", func(t *testing.T) {
		b := w.browser(t, "app", "10.2.0.6")
		for name, body := range map[string]fields{"empty": {}, "null": {"email": nil, "password": nil}, "blank": {"email": " ", "password": ""}} {
			if a := b.do(t, http.MethodPost, "/sessions", body).want(t, 422, "validation_failed"); a.fields["email"] == nil || a.fields["password"] == nil {
				t.Errorf("%s: %v", name, a.fields)
			}
		}
		b.login(t, "a\x00@example.com", "x").want(t, 422, "validation_failed")
		b.login(t, strings.Repeat("a", 5000)+"@example.com", "x").want(t, 422, "validation_failed")
	})

	t.Run("who am I", func(t *testing.T) {
		p := coretest.Customer(t, w.PG, coretest.WithSecondFactor(time.Now().Add(-time.Hour)))
		b := w.browser(t, "app", "10.3.0.1")
		w.fullSession(t, b, p.ID, 0)
		w.exec(t, "UPDATE users SET daily_limit_cents = 200000 WHERE id = $1", p.ID)
		w.exec(t, "UPDATE recovery_codes SET used_at = now() WHERE code_hash = (SELECT min(code_hash) FROM recovery_codes WHERE user_id = $1)", p.ID)
		w.exec(t, `INSERT INTO daily_usage (user_id, day, kind, used_cents) SELECT $1, (now() AT TIME ZONE 'America/Sao_Paulo')::date - ago, kind, cents
			FROM (VALUES (0, 'transfer', 123), (0, 'deposit', 7000), (1, 'transfer', 90000)) v (ago, kind, cents)`, p.ID)
		a := b.do(t, http.MethodGet, "/me", nil).want(t, 200, "")
		confirmed := one[time.Time](t, w, "SELECT confirmed_at FROM second_factors WHERE user_id = $1", p.ID)
		for name, want := range map[string]any{"id": p.ID.String(), "email": p.Email, "display_name": p.Name, "second_factor_enabled": true,
			"second_factor_trusted_at": confirmed.Add(24 * time.Hour).UTC().Format(time.RFC3339Nano), "recovery_codes_left": 9.0,
			"daily_limit_cents": 200000.0, "daily_used_cents": 123.0} {
			if a.body[name] != want {
				t.Errorf("%s = %v, want %v", name, a.body[name], want)
			}
		}
		admin, c := coretest.Admin(t, w.PG), w.browser(t, "admin", "10.3.0.1")
		w.fullSession(t, c, admin.ID, 0)
		if a := c.do(t, http.MethodGet, "/me", nil).want(t, 200, ""); len(a.body) != 3 || a.body["id"] != admin.ID.String() || a.body["email"] != admin.Email || a.body["display_name"] != admin.Name {
			t.Errorf("administrator: %s", a.raw)
		}
	})

	t.Run("log out", func(t *testing.T) {
		p := coretest.Customer(t, w.PG)
		b, other := w.browser(t, "app", "10.4.0.1"), w.browser(t, "app", "10.4.0.1")
		b.login(t, p.Email, p.Password).want(t, 200, "")
		other.login(t, p.Email, p.Password).want(t, 200, "")
		copied := w.browser(t, "app", "10.4.0.1")
		copied.set("flowbank_app", b.cookie("flowbank_app"))
		known := b.cookie("flowbank_app_browser")
		a := b.do(t, http.MethodDelete, "/sessions/current", nil).want(t, 204, "")
		if c := a.cookies["flowbank_app"]; len(a.cookies) != 1 || c == nil || c.MaxAge >= 0 || c.Value != "" || c.Path != "/" {
			t.Errorf("cookies %v, want only the session erased", a.header["Set-Cookie"])
		}
		if b.cookie("flowbank_app") != "" || b.cookie("flowbank_app_browser") != known {
			t.Error("the browser should forget the session and stay known")
		}
		copied.do(t, http.MethodGet, "/me", nil).want(t, 401, "unauthenticated")
		if !other.alive(t) {
			t.Error("the other session ended too")
		}
		if n := w.events(t, "logout", p.ID); n != 1 {
			t.Errorf("%d logout events, want 1", n)
		}
	})

	t.Run("logging out of a session that changed under the request", func(t *testing.T) {
		p := coretest.Customer(t, w.PG)
		h, err := identity.NewAppHandler(w.pool["app"])
		must(t, err)
		// Sem WriteCookies no caminho, um cookie entregue aqui derrubaria o teste.
		ctx := session.NewContext(t.Context(), session.Session{UserID: p.ID, Audience: "app", Stage: "full", TokenHash: [32]byte{1}})
		if answer, err := h.Logout(ctx, appapi.LogoutRequestObject{}); !errors.Is(err, session.ErrStale) || answer != nil {
			t.Errorf("got %v, %v; want ErrStale", answer, err)
		}
		if n := w.events(t, "logout", p.ID); n != 0 {
			t.Errorf("%d logout events, want none", n)
		}
	})

	t.Run("log the others out", func(t *testing.T) {
		p := coretest.Customer(t, w.PG)
		b, other, stranger := w.browser(t, "app", "10.4.0.2"), w.browser(t, "app", "10.4.0.2"), w.browser(t, "app", "10.4.0.2")
		for _, x := range []*browser{b, other} {
			x.login(t, p.Email, p.Password).want(t, 200, "")
		}
		s := coretest.Customer(t, w.PG)
		stranger.login(t, s.Email, s.Password).want(t, 200, "")
		before := b.cookie("flowbank_app_browser")
		wantCookies(t, b.do(t, http.MethodDelete, "/sessions/others", nil).want(t, 204, ""), "flowbank_app_browser")
		if b.cookie("flowbank_app_browser") == before {
			t.Error("the known browser cookie is the one that stopped working")
		}
		if !b.alive(t) || other.alive(t) || !stranger.alive(t) {
			t.Error("want only the other session of this person ended")
		}
	})

	for _, audience := range []string{"app", "admin"} {
		t.Run("change the password, "+audience, func(t *testing.T) {
			p, ip := coretest.Customer(t, w.PG), "10.5.0.1"
			if audience == "admin" {
				p = coretest.Admin(t, w.PG)
			}
			b, other, thief := w.browser(t, audience, ip), w.browser(t, audience, ip), w.browser(t, audience, ip)
			w.fullSession(t, b, p.ID, time.Minute)
			w.fullSession(t, other, p.ID, time.Minute)
			thief.set("flowbank_"+audience, b.cookie("flowbank_"+audience))

			if a := b.changePassword(t, "", "curta").want(t, 422, "validation_failed"); len(a.fields) != 2 || a.fields["current_password"] == nil || a.fields["new_password"] == nil {
				t.Errorf("fields %v", a.fields)
			}
			b.changePassword(t, p.Password, "x "+p.Email+" x").want(t, 422, "validation_failed")
			b.changePassword(t, p.Password+"x", anotherPassword).want(t, 401, "invalid_credentials")
			if n := w.failures(t, ip+" "+p.Email); n != 1 {
				t.Errorf("%d attempts counted, want 1", n)
			}
			if actor := w.actors(t, "login_failed", p.ID); actor != p.ID.String() {
				t.Errorf("a wrong password inside the session was recorded as made by %q", actor)
			}

			a := b.changePassword(t, p.Password, anotherPassword).want(t, 204, "")
			wantCookies(t, a, "flowbank_"+audience, "flowbank_"+audience+"_browser")
			if n := w.failures(t, ip+" "+p.Email); n != 1 {
				t.Errorf("%d attempts counted, want still 1: the right one is discounted", n)
			}
			if n := w.events(t, "password_changed", p.ID); n != 1 {
				t.Errorf("%d password_changed events, want 1", n)
			}
			if !b.alive(t) || other.alive(t) || thief.alive(t) {
				t.Error("want this session alive with a new token, the other ended and the old token refused")
			}
			w.browser(t, audience, ip).login(t, p.Email, p.Password).want(t, 401, "invalid_credentials")
			w.browser(t, audience, ip).login(t, p.Email, anotherPassword).want(t, 200, "")

			for range 3 { // já eram 2
				b.changePassword(t, "errada", anotherPassword+"2").want(t, 401, "invalid_credentials")
			}
			b.changePassword(t, anotherPassword, anotherPassword+"2").want(t, 429, "rate_limited")
		})
	}

	t.Run("change the password with the second factor", func(t *testing.T) {
		for audience, p := range map[string]*coretest.Person{
			"app": coretest.Customer(t, w.PG, coretest.WithSecondFactor(time.Now().Add(-time.Hour))), "admin": coretest.Admin(t, w.PG)} {
			b := w.browser(t, audience, "10.5.0.2")
			w.fullSession(t, b, p.ID, 6*time.Minute)
			before := one[string](t, w, "SELECT password_hash FROM users WHERE id = $1", p.ID)
			b.changePassword(t, p.Password+"x", anotherPassword).want(t, 401, "invalid_credentials")
			b.changePassword(t, p.Password, anotherPassword).want(t, 403, "step_up_required")
			if one[string](t, w, "SELECT password_hash FROM users WHERE id = $1", p.ID) != before || !b.alive(t) || w.events(t, "password_changed", p.ID) != 0 {
				t.Errorf("%s: something changed without the code", audience)
			}
			if n := w.failures(t, "10.5.0.2 "+p.Email); n != 1 {
				t.Errorf("%s: %d attempts counted, want only the wrong one", audience, n)
			}
			w.exec(t, "UPDATE sessions SET strong_auth_at = clock_timestamp() WHERE user_id = $1", p.ID)
			b.changePassword(t, p.Password, anotherPassword).want(t, 204, "")
			if one[time.Time](t, w, "SELECT strong_auth_at FROM sessions WHERE user_id = $1", p.ID).IsZero() {
				t.Errorf("%s: the recent code was lost", audience)
			}
		}
	})
}
