package identity_test

import (
	"bytes"
	"encoding/base32"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"flowbank/core/internal/coretest"
	"flowbank/pkg/platform/totp"
)

// code devolve o código do intervalo atual, ou de quantos estiverem à frente. Com 0 e 1, ele não vence durante o teste.
func code(secret []byte, ahead int64) string { return totp.Code(secret, time.Now().Unix()/30+ahead) }

// wrong não é nenhum dos códigos que secret aceitaria agora ou logo depois.
func wrong(secret []byte) string {
	for _, c := range []string{"000000", "111111", "222222", "333333", "444444"} {
		if c != code(secret, -1) && c != code(secret, 0) && c != code(secret, 1) && c != code(secret, 2) {
			return c
		}
	}
	panic("unreachable")
}

// spoken escreve um código de recuperação como uma pessoa o digitaria.
func spoken(recovery string) string {
	c := strings.ToLower(recovery)
	return " " + c[:4] + "-" + c[4:8] + " " + c[8:12] + "-" + c[12:]
}

func (b *browser) submit(t *testing.T, code string) answer {
	t.Helper()
	return b.do(t, http.MethodPost, "/sessions/current/second-factor", fields{"code": code})
}

func (b *browser) stepUp(t *testing.T, code string) answer {
	t.Helper()
	return b.do(t, http.MethodPost, "/sessions/current/step-up", fields{"code": code})
}

// begin pede um segredo novo. Sem code, o campo não vai.
func (b *browser) begin(t *testing.T, password, code string) answer {
	t.Helper()
	body := fields{"password": password}
	if code != "" {
		body["code"] = code
	}
	return b.do(t, http.MethodPost, "/me/second-factor", body)
}

func (b *browser) confirm(t *testing.T, code string) answer {
	t.Helper()
	return b.do(t, http.MethodPost, "/me/second-factor/confirm", fields{"code": code})
}

func (b *browser) turnOff(t *testing.T) answer {
	t.Helper()
	return b.do(t, http.MethodDelete, "/me/second-factor", nil)
}

// secret é o que begin mostrou.
func (a answer) secret(t *testing.T) []byte {
	t.Helper()
	text, _ := a.body["secret"].(string)
	secret, err := base32.StdEncoding.DecodeString(text)
	if err != nil || len(secret) != 20 {
		t.Fatalf("no 160-bit secret in %d %s", a.status, a.raw)
	}
	return secret
}

func (a answer) recoveryCodes(t *testing.T) (codes []string) {
	t.Helper()
	list, _ := a.body["recovery_codes"].([]any)
	for _, c := range list {
		text, _ := c.(string)
		codes = append(codes, text)
	}
	if len(codes) != 10 {
		t.Fatalf("want 10 recovery codes: %d %s", a.status, a.raw)
	}
	return codes
}

// protected cria um cliente que tem o segundo fator há uma hora.
func (w *world) protected(t *testing.T) *coretest.Person {
	t.Helper()
	return coretest.Customer(t, w.PG, coretest.WithSecondFactor(time.Now().Add(-time.Hour)))
}

// half abre uma sessão à espera do código.
func (w *world) half(t *testing.T, audience, ip string, p *coretest.Person) *browser {
	t.Helper()
	b := w.browser(t, audience, ip)
	if a := b.login(t, p.Email, p.Password).want(t, 200, ""); a.body["stage"] != "second_factor" {
		t.Fatalf("stage %v", a.body["stage"])
	}
	return b
}

// inside abre uma sessão completa, com o último código aceito há age.
func (w *world) inside(t *testing.T, ip string, p *coretest.Person, age time.Duration) *browser {
	t.Helper()
	b := w.browser(t, "app", ip)
	w.fullSession(t, b, p.ID, age)
	return b
}

func (w *world) codesLeft(t *testing.T, who uuid.UUID) int {
	t.Helper()
	return one[int](t, w, "SELECT count(*) FROM recovery_codes WHERE user_id = $1 AND used_at IS NULL", who)
}

func (w *world) lastStep(t *testing.T, who uuid.UUID) int64 {
	t.Helper()
	return one[int64](t, w, "SELECT coalesce(max(last_used_step), -1) FROM second_factors WHERE user_id = $1", who)
}

func (w *world) replaced(t *testing.T, who uuid.UUID, method string) int {
	t.Helper()
	return one[int](t, w, `SELECT count(*) FROM outbox_events WHERE data = jsonb_build_object('action', 'second_factor_replaced',
		'actor_user_id', $1::uuid, 'subject_user_id', $1::uuid, 'process', 'core_api', 'details', jsonb_build_object('method', $2::text))`, who, method)
}

func TestSecondFactor(t *testing.T) {
	w := start(t)

	for _, audience := range []string{"app", "admin"} {
		person := func(t *testing.T) *coretest.Person {
			t.Helper()
			if audience == "admin" {
				return coretest.Admin(t, w.PG)
			}
			return w.protected(t)
		}
		strong := func(t *testing.T, p *coretest.Person) bool {
			t.Helper()
			return one[bool](t, w, "SELECT coalesce(bool_or(strong_auth_at > now() - interval '1 minute'), false) FROM sessions WHERE user_id = $1", p.ID)
		}
		copyOf := func(t *testing.T, b *browser) *browser {
			t.Helper()
			c := w.browser(t, audience, b.ip)
			c.set("flowbank_"+audience, b.cookie("flowbank_"+audience))
			return c
		}

		t.Run("log in with the code of the application, "+audience, func(t *testing.T) {
			p := person(t)
			b := w.half(t, audience, "10.10.0.1", p)
			old, now := copyOf(t, b), code(p.TOTPSecret, 0)
			a := b.submit(t, now[:3]+" "+now[3:]).want(t, 200, "")
			wantCookies(t, a, "flowbank_"+audience, "flowbank_"+audience+"_browser")
			if a.body["stage"] != "full" || !b.alive(t) || !strong(t, p) {
				t.Errorf("%s: want a full session with a recent code", a.raw)
			}
			old.do(t, http.MethodDelete, "/sessions/current", nil).want(t, 401, "unauthenticated")
			old.submit(t, code(p.TOTPSecret, 1)).want(t, 401, "unauthenticated")
			if in, tried := w.events(t, "login_succeeded", p.ID), w.failures(t, p.ID.String()); in != 1 || tried != 0 {
				t.Errorf("%d login_succeeded events and %d attempts still counted, want 1 and 0", in, tried)
			}
			b.changePassword(t, p.Password, anotherPassword).want(t, 204, "")

			again := w.browser(t, audience, "10.10.0.1")
			again.login(t, p.Email, anotherPassword).want(t, 200, "")
			if a := again.submit(t, now).want(t, 401, "invalid_code"); !strings.Contains(a.body["title"].(string), "próximo") { //nolint:errcheck // outro tipo derruba o teste
				t.Errorf("the message does not say to wait for the next code: %s", a.raw)
			}
			if failed, tried := w.events(t, "second_factor_failed", p.ID), w.failures(t, p.ID.String()); failed != 1 || tried != 1 || w.actors(t, "second_factor_failed", p.ID) != p.ID.String() {
				t.Errorf("%d second_factor_failed events and %d attempts, want 1 and 1", failed, tried)
			}
			if again.alive(t) {
				t.Error("a used code let someone in")
			}
			again.submit(t, code(p.TOTPSecret, 1)).want(t, 200, "") // a sessão continua à espera
		})

		t.Run("log in with a recovery code, "+audience, func(t *testing.T) {
			p := person(t)
			b := w.half(t, audience, "10.10.0.2", p)
			wantCookies(t, b.submit(t, spoken(p.RecoveryCodes[3])).want(t, 200, ""), "flowbank_"+audience, "flowbank_"+audience+"_browser")
			if !b.alive(t) || strong(t, p) || w.codesLeft(t, p.ID) != 9 {
				t.Errorf("%d codes left; want a full session without a recent code and 9", w.codesLeft(t, p.ID))
			}
			if used, in := w.events(t, "recovery_code_used", p.ID), w.events(t, "login_succeeded", p.ID); used != 1 || in != 1 {
				t.Errorf("%d recovery_code_used and %d login_succeeded events, want 1 and 1", used, in)
			}
			b.changePassword(t, p.Password, anotherPassword).want(t, 403, "step_up_required")
			b.stepUp(t, p.RecoveryCodes[4]).want(t, 401, "invalid_code")
			if w.codesLeft(t, p.ID) != 9 {
				t.Error("the step-up spent a recovery code")
			}
			w.half(t, audience, "10.10.0.2", p).submit(t, p.RecoveryCodes[3]).want(t, 401, "invalid_code")
			w.half(t, audience, "10.10.0.2", p).submit(t, w.protected(t).RecoveryCodes[0]).want(t, 401, "invalid_code") // de outra pessoa
		})

		t.Run("step-up, "+audience, func(t *testing.T) {
			p, b := person(t), w.browser(t, audience, "10.10.0.3")
			w.fullSession(t, b, p.ID, 6*time.Minute)
			old := copyOf(t, b)
			b.changePassword(t, p.Password, anotherPassword).want(t, 403, "step_up_required")
			b.stepUp(t, wrong(p.TOTPSecret)).want(t, 401, "invalid_code")
			if !b.alive(t) || strong(t, p) {
				t.Error("a wrong code should leave the session as it was")
			}
			a := b.stepUp(t, code(p.TOTPSecret, 0)).want(t, 200, "")
			wantCookies(t, a, "flowbank_"+audience)
			if a.body["stage"] != "full" || !b.alive(t) || old.alive(t) || !strong(t, p) {
				t.Errorf("%s: want a new token and a recent code", a.raw)
			}
			b.stepUp(t, code(p.TOTPSecret, 0)).want(t, 401, "invalid_code")
			b.changePassword(t, p.Password, anotherPassword).want(t, 204, "")
		})
	}

	t.Run("a step-up without the second factor", func(t *testing.T) {
		b := w.inside(t, "10.10.0.4", coretest.Customer(t, w.PG), 0)
		b.stepUp(t, "123456").want(t, 401, "invalid_code")
	})

	t.Run("a code sent by who is already in", func(t *testing.T) {
		p := w.protected(t)
		b := w.inside(t, "10.10.0.4", p, 0)
		b.submit(t, p.RecoveryCodes[0]).want(t, 401, "invalid_code")
		b.submit(t, code(p.TOTPSecret, 0)).want(t, 401, "invalid_code")
		if w.codesLeft(t, p.ID) != 10 || w.lastStep(t, p.ID) != 0 || w.failures(t, p.ID.String()) != 0 || !b.alive(t) {
			t.Error("a code was spent or counted for nothing")
		}
	})

	t.Run("not a code", func(t *testing.T) {
		p := w.protected(t)
		half, in := w.half(t, "app", "10.10.0.5", p), w.inside(t, "10.10.0.5", p, 0)
		for _, typed := range []any{nil, "", " - ", "12345", "1234567", "12345a", "１２３４５６", "123456\x00", strings.Repeat("A", 15), strings.Repeat("A", 17), "ABCDEFGH1JKLMNOP", 123456} {
			for path, b := range map[string]*browser{"/sessions/current/second-factor": half, "/sessions/current/step-up": in, "/me/second-factor/confirm": in} {
				if a := b.do(t, http.MethodPost, path, fields{"code": typed}).want(t, 422, "validation_failed"); a.fields["code"] == nil {
					t.Errorf("%s %q: %s", path, typed, a.raw)
				}
			}
			if typed != nil {
				if a := in.do(t, http.MethodPost, "/me/second-factor", fields{"password": p.Password, "code": typed}).want(t, 422, "validation_failed"); a.fields["code"] == nil {
					t.Errorf("start %q: %s", typed, a.raw)
				}
			}
		}
		if n := w.failures(t, p.ID.String()); n != 0 {
			t.Errorf("%d attempts counted, want none", n)
		}
	})

	t.Run("5 wrong codes", func(t *testing.T) {
		p := w.protected(t)
		half, in := w.half(t, "app", "10.10.0.6", p), w.inside(t, "10.10.1.6", p, 0)
		bad := wrong(p.TOTPSecret)
		in.stepUp(t, code(p.TOTPSecret, 0)).want(t, 200, "") // o certo não conta
		for _, try := range []func() answer{
			func() answer { return half.submit(t, bad) }, func() answer { return in.stepUp(t, bad) }, func() answer { return in.confirm(t, bad) },
			func() answer { return in.begin(t, p.Password, bad) }, func() answer { return half.submit(t, strings.Repeat("A", 16)) }} {
			try().want(t, 401, "invalid_code")
		}
		next, before := code(p.TOTPSecret, 1), w.lastStep(t, p.ID)
		half.submit(t, next).want(t, 429, "rate_limited")
		half.submit(t, p.RecoveryCodes[0]).want(t, 429, "rate_limited")
		in.stepUp(t, next).want(t, 429, "rate_limited")
		in.begin(t, p.Password, next).want(t, 429, "rate_limited")
		if w.lastStep(t, p.ID) != before || w.codesLeft(t, p.ID) != 10 || w.events(t, "second_factor_failed", p.ID) != 5 {
			t.Error("over the limit, a code was looked at")
		}
		if n := w.failures(t, "10.10.1.6 "+p.Email); n != 0 {
			t.Errorf("%d right passwords counted", n)
		}
		w.exec(t, "UPDATE auth_counters SET window_started_at = now() - interval '5 minutes' WHERE bucket LIKE '%' || $1", p.ID.String())
		half.submit(t, next).want(t, 200, "")
	})

	t.Run("the same code 20 times at once", func(t *testing.T) {
		for name, codeOf := range map[string]func(p *coretest.Person) string{
			"application": func(p *coretest.Person) string { return code(p.TOTPSecret, 0) },
			"recovery":    func(p *coretest.Person) string { return p.RecoveryCodes[0] },
		} {
			t.Run(name+", 20 sessions", func(t *testing.T) {
				p, answers := w.protected(t), make([]answer, 20)
				browsers := make([]*browser, len(answers))
				together(len(browsers), func(i int) { browsers[i] = w.half(t, "app", "10.10.0.7", p) })
				typed := codeOf(p)
				w.hold(t, p.ID, 5, func() { // 5 é quantos o limite deixa conferir
					together(len(answers), func(i int) { answers[i] = browsers[i].submit(t, typed) })
				})
				in, refused, late := count(answers, 200, ""), count(answers, 401, "invalid_code"), count(answers, 429, "rate_limited")
				if in != 1 || refused < 4 || in+refused+late != len(answers) || w.events(t, "login_succeeded", p.ID) != 1 {
					t.Errorf("%d got in, %d refused and %d over the limit; want 1 in", in, refused, late)
				}
			})
			t.Run(name+", one session", func(t *testing.T) {
				p, answers := w.protected(t), make([]answer, 20)
				b := w.half(t, "app", "10.10.0.8", p)
				typed := codeOf(p)
				w.hold(t, p.ID, 5, func() {
					together(len(answers), func(i int) {
						c := w.browser(t, "app", b.ip)
						c.set("flowbank_app", b.cookie("flowbank_app"))
						answers[i] = c.submit(t, typed)
					})
				})
				if in, gone, late := count(answers, 200, ""), count(answers, 401, "unauthenticated"), count(answers, 429, "rate_limited"); in != 1 || in+gone+late != len(answers) {
					t.Errorf("%d got in, %d without a session and %d over the limit; want 1 in", in, gone, late)
				}
				if n := w.sessions(t, p.ID); n != 1 {
					t.Errorf("%d sessions, want 1", n)
				}
			})
		}
	})

	t.Run("turn on", func(t *testing.T) {
		const ip = "10.11.0.1"
		p := coretest.Customer(t, w.PG)
		b, other := w.browser(t, "app", ip), w.browser(t, "app", ip)
		b.login(t, p.Email, p.Password).want(t, 200, "")
		other.login(t, p.Email, p.Password).want(t, 200, "")
		known := other.cookie("flowbank_app_browser")

		b.confirm(t, "123456").want(t, 401, "invalid_code") // ninguém pediu
		if a := b.begin(t, "", "").want(t, 422, "validation_failed"); a.fields["password"] == nil {
			t.Errorf("fields %v", a.fields)
		}
		b.begin(t, p.Password+"x", "").want(t, 401, "invalid_credentials")
		if n := w.failures(t, ip+" "+p.Email); n != 1 || w.actors(t, "login_failed", p.ID) != p.ID.String() {
			t.Errorf("%d attempts counted by %q, want 1 by the person of the session", n, w.actors(t, "login_failed", p.ID))
		}

		first := b.begin(t, p.Password, "").want(t, 200, "")
		a := b.begin(t, p.Password, "").want(t, 200, "")
		wantCookies(t, a)
		secret := a.secret(t)
		uri, err := url.Parse(a.body["otpauth_uri"].(string)) //nolint:errcheck // outro tipo derruba o teste
		must(t, err)
		if q := uri.Query(); uri.Scheme != "otpauth" || uri.Host != "totp" || uri.Path != "/FlowBank:"+p.Email || q.Get("issuer") != "FlowBank" || q.Get("secret") != a.body["secret"] {
			t.Errorf("otpauth_uri %s", uri)
		}
		expires, err := time.Parse(time.RFC3339, a.body["expires_at"].(string)) //nolint:errcheck // outro tipo derruba o teste
		must(t, err)
		if expires.Location() != time.UTC {
			t.Errorf("expires_at %v is not in UTC, like the other times of the contract", a.body["expires_at"])
		}
		if left := time.Until(expires); left < 9*time.Minute+50*time.Second || left > 10*time.Minute+5*time.Second {
			t.Errorf("expires in %v, want 10 minutes", left)
		}
		if me := b.do(t, http.MethodGet, "/me", nil); me.body["second_factor_enabled"] != false || !other.alive(t) {
			t.Error("asking for a secret changed something")
		}
		b.confirm(t, code(first.secret(t), 0)).want(t, 401, "invalid_code") // o segundo pedido substituiu o primeiro
		b.confirm(t, strings.Repeat("A", 16)).want(t, 401, "invalid_code")

		now := code(secret, 0)
		done := b.confirm(t, now).want(t, 200, "")
		wantCookies(t, done, "flowbank_app", "flowbank_app_browser")
		codes := done.recoveryCodes(t)
		me := b.do(t, http.MethodGet, "/me", nil).want(t, 200, "")
		if me.body["second_factor_enabled"] != true || me.body["recovery_codes_left"] != 10.0 || me.body["second_factor_trusted_at"] == nil {
			t.Errorf("GET /me: %s", me.raw)
		}
		if other.alive(t) || w.sessions(t, p.ID) != 1 || w.events(t, "second_factor_enabled", p.ID) != 1 {
			t.Error("want the other session ended and one second_factor_enabled event")
		}
		w.fillIP(t, "app", ip)
		stranger := w.browser(t, "app", ip)
		stranger.set("flowbank_app_browser", known)
		stranger.login(t, p.Email, p.Password).want(t, 429, "rate_limited") // deixou de ser conhecido
		kept := w.browser(t, "app", ip)
		kept.set("flowbank_app_browser", b.cookie("flowbank_app_browser"))
		if a := kept.login(t, p.Email, p.Password).want(t, 200, ""); a.body["stage"] != "second_factor" {
			t.Errorf("stage %v", a.body["stage"])
		}
		kept.submit(t, now).want(t, 401, "invalid_code") // já usado, ao confirmar
		kept.submit(t, spoken(codes[9])).want(t, 200, "")
		b.changePassword(t, p.Password, anotherPassword).want(t, 204, "") // o código da confirmação é recente
	})

	t.Run("confirm after 10 minutes", func(t *testing.T) {
		p := w.protected(t)
		b := w.inside(t, "10.11.0.2", p, 0)
		secret := b.begin(t, p.Password, code(p.TOTPSecret, 0)).want(t, 200, "").secret(t)
		w.exec(t, "UPDATE second_factors SET pending_expires_at = now() - interval '1 millisecond' WHERE user_id = $1", p.ID)
		b.confirm(t, code(secret, 0)).want(t, 401, "invalid_code")
		if w.codesLeft(t, p.ID) != 10 || w.events(t, "second_factor_enabled", p.ID)+w.replaced(t, p.ID, "app_code") != 0 {
			t.Error("an expired secret changed something")
		}
		w.half(t, "app", "10.11.0.2", p).submit(t, code(p.TOTPSecret, 1)).want(t, 200, "") // o antigo continua valendo
	})

	for method, codeOf := range map[string]func(p *coretest.Person) string{
		"app_code":      func(p *coretest.Person) string { return code(p.TOTPSecret, 0) },
		"recovery_code": func(p *coretest.Person) string { return spoken(p.RecoveryCodes[0]) },
	} {
		t.Run("replace with "+method, func(t *testing.T) {
			const ip = "10.11.0.3"
			p := w.protected(t)
			// Um código de recuperação usado para entrar não diz nada sobre o que começou a troca.
			w.half(t, "app", ip, p).submit(t, p.RecoveryCodes[9]).want(t, 200, "")
			b, other, typed := w.inside(t, ip, p, time.Hour), w.inside(t, ip, p, 0), codeOf(p)
			unspent := func(left int) bool { return w.lastStep(t, p.ID) == 0 && w.codesLeft(t, p.ID) == left }

			if a := b.begin(t, p.Password, "").want(t, 422, "validation_failed"); a.fields["code"] == nil {
				t.Errorf("fields %v", a.fields)
			}
			if a := b.begin(t, "", typed).want(t, 422, "validation_failed"); a.fields["password"] == nil {
				t.Errorf("fields %v", a.fields)
			}
			b.begin(t, p.Password+"x", typed).want(t, 401, "invalid_credentials")
			if !unspent(9) {
				t.Fatal("the code was spent without the password")
			}

			a := b.begin(t, p.Password, typed).want(t, 200, "")
			wantCookies(t, a)
			if unspent(9) {
				t.Error("the code was not spent")
			}
			b.begin(t, p.Password, typed).want(t, 401, "invalid_code") // gasto, mesmo sem concluir
			if !other.alive(t) {
				t.Error("starting the replacement ended a session")
			}
			w.half(t, "app", ip, p).submit(t, code(p.TOTPSecret, 1)).want(t, 200, "") // o antigo vale até o novo ser confirmado
			b.confirm(t, code(p.TOTPSecret, 1)).want(t, 401, "invalid_code")

			// O antigo já usou o intervalo seguinte; o novo vale assim mesmo, no de agora.
			secret := a.secret(t)
			done := b.confirm(t, code(secret, 0)).want(t, 200, "")
			wantCookies(t, done, "flowbank_app", "flowbank_app_browser")
			codes := done.recoveryCodes(t)
			if w.replaced(t, p.ID, method) != 1 || w.events(t, "second_factor_enabled", p.ID) != 0 {
				t.Errorf("want one second_factor_replaced event with %s", method)
			}
			if other.alive(t) || !b.alive(t) || w.sessions(t, p.ID) != 1 || w.codesLeft(t, p.ID) != 10 {
				t.Error("want only this session, and 10 codes")
			}
			if trusted := one[bool](t, w, "SELECT confirmed_at > now() - interval '1 minute' FROM second_factors WHERE user_id = $1", p.ID); !trusted {
				t.Error("the 24 hours of the lower limit did not start again")
			}
			w.exec(t, "DELETE FROM auth_counters")
			half := w.half(t, "app", ip, p)
			half.submit(t, p.RecoveryCodes[5]).want(t, 401, "invalid_code")
			w.exec(t, "UPDATE second_factors SET last_used_step = 0 WHERE user_id = $1", p.ID)
			half.submit(t, code(p.TOTPSecret, 1)).want(t, 401, "invalid_code")
			half.submit(t, codes[0]).want(t, 200, "")
			w.half(t, "app", ip, p).submit(t, code(secret, 1)).want(t, 200, "")
		})
	}

	t.Run("turn off", func(t *testing.T) {
		const ip = "10.11.0.4"
		p := w.protected(t)
		b, other := w.inside(t, ip, p, 6*time.Minute), w.inside(t, ip, p, 0)
		w.exec(t, "UPDATE sessions SET strong_auth_at = now() - interval '6 minutes' WHERE user_id = $1", p.ID)
		old := b.cookie("flowbank_app")
		b.turnOff(t).want(t, 403, "step_up_required")
		if !other.alive(t) || w.codesLeft(t, p.ID) != 10 || one[int](t, w, "SELECT browser_epoch FROM users WHERE id = $1", p.ID) != 0 {
			t.Error("something changed without the code")
		}
		b.stepUp(t, code(p.TOTPSecret, 0)).want(t, 200, "")
		before := b.cookie("flowbank_app")
		wantCookies(t, b.turnOff(t).want(t, 204, ""), "flowbank_app", "flowbank_app_browser")
		if now := b.cookie("flowbank_app"); now == before || now == old || !b.alive(t) || other.alive(t) {
			t.Error("want this session with another token, and the other ended")
		}
		if left := one[int](t, w, "SELECT (SELECT count(*) FROM second_factors WHERE user_id = $1) + (SELECT count(*) FROM recovery_codes WHERE user_id = $1)", p.ID); left != 0 {
			t.Errorf("%d rows of the second factor left", left)
		}
		b.turnOff(t).want(t, 404, "not_found")
		if n := w.events(t, "second_factor_disabled", p.ID); n != 1 {
			t.Errorf("%d second_factor_disabled events, want 1", n)
		}
		if a := w.browser(t, "app", ip).login(t, p.Email, p.Password).want(t, 200, ""); a.body["stage"] != "full" {
			t.Errorf("stage %v", a.body["stage"])
		}
	})

	t.Run("the database refuses the COMMIT of a code", func(t *testing.T) {
		p := w.protected(t)
		b, typed := w.half(t, "app", "10.11.0.5", p), code(p.TOTPSecret, 0)
		t.Run("always", func(t *testing.T) {
			w.refuseCommits(t, 3)
			b.submit(t, typed).want(t, 503, "temporarily_unavailable")
			if w.lastStep(t, p.ID) != 0 || w.events(t, "login_succeeded", p.ID) != 0 || b.alive(t) {
				t.Error("what was undone left something")
			}
		})
		t.Run("once", func(t *testing.T) {
			w.refuseCommits(t, 1)
			wantCookies(t, b.submit(t, typed).want(t, 200, ""), "flowbank_app", "flowbank_app_browser")
			if n := w.events(t, "login_succeeded", p.ID); n != 1 || !b.alive(t) {
				t.Errorf("%d login_succeeded events, want 1", n)
			}
		})
		t.Run("confirming a device", func(t *testing.T) {
			w.exec(t, "UPDATE second_factors SET last_used_step = 0 WHERE user_id = $1", p.ID)
			w.exec(t, "DELETE FROM auth_counters")
			secret := b.begin(t, p.Password, typed).want(t, 200, "").secret(t)
			w.refuseCommits(t, 1)
			codes := b.confirm(t, code(secret, 0)).want(t, 200, "").recoveryCodes(t)
			w.half(t, "app", "10.11.0.5", p).submit(t, codes[0]).want(t, 200, "") // os da resposta são os gravados
		})
	})

	t.Run("no secret and no code outside the answer", func(t *testing.T) {
		var mu sync.Mutex
		var log bytes.Buffer
		previous := slog.Default()
		slog.SetDefault(slog.New(slog.NewJSONHandler(writer(func(b []byte) (int, error) {
			mu.Lock()
			defer mu.Unlock()
			return log.Write(b)
		}), &slog.HandlerOptions{Level: slog.LevelDebug})))
		t.Cleanup(func() { slog.SetDefault(previous) })

		p := w.protected(t)
		b, raw := w.inside(t, "10.11.0.6", p, 0), ""
		see := func(a answer) answer { raw += a.raw; return a }
		first, bad := code(p.TOTPSecret, 0), wrong(p.TOTPSecret)
		see(b.stepUp(t, bad).want(t, 401, "invalid_code"))
		see(b.begin(t, p.Password, p.RecoveryCodes[0]+"A").want(t, 422, "validation_failed"))
		a := b.begin(t, p.Password, first).want(t, 200, "")
		hidden := []string{"recovery " + p.RecoveryCodes[0], "secret " + a.body["secret"].(string), //nolint:errcheck // outro tipo derruba o teste
			"secret " + base32.StdEncoding.EncodeToString(p.TOTPSecret), "code " + first, "code " + bad}
		secret := a.secret(t)
		t.Run("while the database refuses", func(t *testing.T) {
			w.refuseCommits(t, 3)
			see(b.confirm(t, code(secret, 0)).want(t, 503, "temporarily_unavailable"))
		})
		// Um segredo gravado que não abre é erro interno, e a causa vai para o log.
		sealed := one[[]byte](t, w, "SELECT secret_ciphertext FROM second_factors WHERE user_id = $1", p.ID)
		w.exec(t, "UPDATE second_factors SET secret_ciphertext = '\\x00' WHERE user_id = $1", p.ID)
		see(b.stepUp(t, code(p.TOTPSecret, 1)).want(t, 500, "internal_error"))
		w.exec(t, "UPDATE second_factors SET secret_ciphertext = $2 WHERE user_id = $1", p.ID, sealed)
		used := code(secret, 0)
		hidden = append(hidden, "code "+used, "code "+code(p.TOTPSecret, 1))
		for _, c := range b.confirm(t, used).want(t, 200, "").recoveryCodes(t) {
			hidden = append(hidden, "recovery "+c)
		}
		see(b.do(t, http.MethodGet, "/me", nil))
		stored := one[string](t, w, "SELECT coalesce(string_agg(data::text, ' '), '') FROM outbox_events WHERE data->>'subject_user_id' = $1", p.ID.String()) +
			one[string](t, w, "SELECT coalesce(string_agg(bucket, ' '), '') FROM auth_counters")
		mu.Lock()
		defer mu.Unlock()
		if !strings.Contains(log.String(), "erro interno") || !strings.Contains(log.String(), "serviço indisponível") {
			t.Fatalf("the failures were not logged: %s", log.String())
		}
		for _, h := range hidden {
			kind, value, _ := strings.Cut(h, " ")
			for place, text := range map[string]string{"an answer": raw, "the log": log.String(), "the database": stored} {
				if kind == "code" { // 6 dígitos aparecem por acaso dentro de um id ou de uma hora
					value = `"` + strings.Trim(value, `"`) + `"`
				}
				if strings.Contains(strings.ToUpper(text), value) {
					t.Errorf("a %s is in %s", kind, place)
				}
			}
		}
	})
}

type writer func([]byte) (int, error)

func (w writer) Write(b []byte) (int, error) { return w(b) }
