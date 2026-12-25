package identity_test

import (
	"bytes"
	"context"
	"encoding/base32"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"flowbank/core/internal/coretest"
	"flowbank/core/internal/identity"
	"flowbank/core/internal/identity/cli"
	"flowbank/core/internal/identity/credential"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/testkit"
)

// act grava um ato de administrador, como o core-admin fará, e devolve o id dele.
func (w *world) act(t *testing.T, kind string, target, by *coretest.Person) (id uuid.UUID) {
	t.Helper()
	must(t, w.pool["admin"].QueryRow(t.Context(), `INSERT INTO admin_actions (kind, target_user_id, reason, requested_by, trace_id)
		VALUES ($1, $2, 'teste', $3, repeat('0', 32)) RETURNING id`, kind, target.ID, by.ID).Scan(&id))
	return id
}

// eraseFactor confirma, por outro administrador, o pedido id de apagar o segundo fator de um cliente.
func (w *world) eraseFactor(t *testing.T, id uuid.UUID, confirms *coretest.Person) {
	t.Helper()
	_, err := w.pool["admin"].Exec(t.Context(), "UPDATE admin_actions SET status = 'applied', decided_by = $2, decided_at = now() WHERE id = $1", id, confirms.ID)
	must(t, err)
}

// operator responde às perguntas de "admin reset": o e-mail e, com a chave na tela, o código.
type operator struct {
	email  string
	screen bytes.Buffer
}

var keyOnScreen = regexp.MustCompile(`\b[A-Z2-7]{32}\b`)

func (o *operator) Write(b []byte) (int, error) { return o.screen.Write(b) }

func (o *operator) Read(b []byte) (int, error) {
	key := keyOnScreen.Find(o.screen.Bytes())
	if key == nil {
		return copy(b, o.email+"\n"), nil
	}
	secret, err := base32.StdEncoding.DecodeString(string(key))
	return copy(b, code(secret, 0)+"\n"), err
}

func (w *world) adminReset(t *testing.T, p *coretest.Person) {
	t.Helper()
	o := &operator{email: p.Email}
	must(t, cli.ResetAdmin(t.Context(), o, o, w.Owner))
}

// cross faz first e second chegarem à linha da pessoa nesta ordem, os dois já conferidos, e só então a solta. O
// PostgreSQL atende a fila de uma linha na ordem de chegada.
func (w *world) cross(t *testing.T, who uuid.UUID, first, second func()) {
	t.Helper()
	waiting := make(chan struct{})
	w.holdWhile(t, who, func(holder uint32) {
		w.waitBehind(t, holder, 1)
		close(waiting)
		w.waitBehind(t, holder, 2)
	}, func() {
		var both sync.WaitGroup
		both.Go(first)
		<-waiting
		both.Go(second)
		both.Wait()
	})
}

// A sessão à espera do código cruza com tudo que muda a credencial.
func TestCodeCrossings(t *testing.T) {
	w := start(t)
	run, wait := lanes(t)
	defer wait()
	boss, second := coretest.Admin(t, w.PG), coretest.Admin(t, w.PG)

	for name, tc := range map[string]struct {
		audience string
		stays    bool // a sessão de quem mudou continua
		keeps    bool // o segundo fator e os códigos são os mesmos depois
		// prepare roda antes do cruzamento e devolve a mudança.
		prepare func(t *testing.T, b *browser, p *coretest.Person) (change func())
	}{
		"the password changes": {"app", true, true, func(t *testing.T, b *browser, p *coretest.Person) func() {
			return func() { b.changePassword(t, p.Password, anotherPassword).want(t, 204, "") }
		}},
		"the other sessions end": {"app", true, true, func(t *testing.T, b *browser, _ *coretest.Person) func() {
			return func() { b.do(t, http.MethodDelete, "/sessions/others", nil).want(t, 204, "") }
		}},
		"an administrator ends the sessions": {"app", false, true, func(t *testing.T, _ *browser, p *coretest.Person) func() {
			return func() { w.act(t, "revoke_sessions", p, boss) }
		}},
		"two administrators erase the second factor": {"app", false, false, func(t *testing.T, _ *browser, p *coretest.Person) func() {
			id := w.act(t, "reset_second_factor", p, boss)
			return func() { w.eraseFactor(t, id, second) }
		}},
		"the device is replaced": {"app", true, false, func(t *testing.T, b *browser, p *coretest.Person) func() {
			secret := b.begin(t, p.Password, p.RecoveryCodes[9]).secret(t)
			return func() { b.confirm(t, code(secret, 0)).want(t, 200, "") }
		}},
		"the second factor is turned off": {"app", true, false, func(t *testing.T, b *browser, _ *coretest.Person) func() {
			return func() { b.turnOff(t).want(t, 204, "") }
		}},
		"an administrator changes the password": {"admin", true, true, func(t *testing.T, b *browser, p *coretest.Person) func() {
			return func() { b.changePassword(t, p.Password, anotherPassword).want(t, 204, "") }
		}},
		"admin reset": {"admin", false, false, func(t *testing.T, _ *browser, p *coretest.Person) func() {
			return func() { w.adminReset(t, p) }
		}},
		"admin remove": {"admin", false, false, func(t *testing.T, _ *browser, p *coretest.Person) func() {
			return func() {
				_, err := w.Owner.Exec(t.Context(), "SELECT remove_admin($1)", p.ID)
				must(t, err)
			}
		}},
	} {
		for kind, codeOf := range map[string]func(p *coretest.Person) string{
			"code":          func(p *coretest.Person) string { return code(p.TOTPSecret, 0) },
			"recovery code": func(p *coretest.Person) string { return p.RecoveryCodes[0] },
		} {
			setup := func(t *testing.T, here, away string) (p *coretest.Person, b, half *browser, change func()) {
				t.Helper()
				p = w.protected(t)
				if tc.audience == "admin" {
					p = coretest.Admin(t, w.PG)
				}
				b = w.browser(t, tc.audience, away)
				w.fullSession(t, b, p.ID, 0)
				change = tc.prepare(t, b, p)
				return p, b, w.half(t, tc.audience, here, p), change
			}
			left := map[bool]int{true: 1, false: 0}[tc.stays]

			run(name+" before the "+kind, func(t *testing.T, here, away string) {
				p, b, half, change := setup(t, here, away)
				typed, used := codeOf(p), w.events(t, "recovery_code_used", p.ID)
				var a answer
				w.cross(t, p.ID, change, func() { a = half.submit(t, typed) })
				a.want(t, 401, "unauthenticated")
				if n := w.sessions(t, p.ID); n != left || b.alive(t) != tc.stays {
					t.Errorf("%d sessions left, want %d", n, left)
				}
				if tc.keeps && (w.lastStep(t, p.ID) != 0 || w.codesLeft(t, p.ID) != 10) {
					t.Error("the code was spent")
				}
				if n := w.failures(t, p.ID.String()); n != 0 {
					t.Errorf("%d attempts counted, want none", n)
				}
				if in, bad := w.events(t, "login_succeeded", p.ID), w.events(t, "second_factor_failed", p.ID); in != 0 || bad != 0 || w.events(t, "recovery_code_used", p.ID) != used {
					t.Errorf("%d login_succeeded and %d second_factor_failed events, want none", in, bad)
				}
			})

			run(name+" after the "+kind, func(t *testing.T, here, away string) {
				p, b, half, change := setup(t, here, away)
				typed := codeOf(p)
				var a answer
				w.cross(t, p.ID, func() { a = half.submit(t, typed) }, change)
				wantCookies(t, a.want(t, 200, ""), "flowbank_"+tc.audience, "flowbank_"+tc.audience+"_browser")
				if half.alive(t) || w.sessions(t, p.ID) != left || b.alive(t) != tc.stays {
					t.Errorf("%d sessions left, want %d", w.sessions(t, p.ID), left)
				}
				// O cookie de navegador conhecido também deixou de valer: no limite do endereço, ele não dispensa mais.
				w.fillIP(t, tc.audience, here)
				half.login(t, p.Email, "senha errada").want(t, 429, "rate_limited")
			})
		}
	}

	// Dentro de uma sessão que outra encerra enquanto o pedido espera.
	for name, op := range map[string]func(t *testing.T, b *browser, p *coretest.Person, pending []byte) answer{
		"step-up": func(t *testing.T, b *browser, p *coretest.Person, _ []byte) answer {
			return b.stepUp(t, code(p.TOTPSecret, 0))
		},
		"start": func(t *testing.T, b *browser, p *coretest.Person, _ []byte) answer {
			return b.begin(t, p.Password, code(p.TOTPSecret, 0))
		},
		"start with a recovery code": func(t *testing.T, b *browser, p *coretest.Person, _ []byte) answer {
			return b.begin(t, p.Password, p.RecoveryCodes[0])
		},
		"confirm": func(t *testing.T, b *browser, _ *coretest.Person, pending []byte) answer {
			return b.confirm(t, code(pending, 0))
		},
		"turn off": func(t *testing.T, b *browser, _ *coretest.Person, _ []byte) answer { return b.turnOff(t) },
	} {
		run("the session ends during "+name, func(t *testing.T, here, away string) {
			p := w.protected(t)
			b, other := w.inside(t, away, p, 0), w.inside(t, here, p, 0)
			pending := other.begin(t, p.Password, p.RecoveryCodes[9]).secret(t)
			state := func() string {
				return one[string](t, w, `SELECT f::text || (SELECT string_agg(r::text, ' ' ORDER BY code_hash) FROM recovery_codes r WHERE r.user_id = f.user_id)
					FROM second_factors f WHERE user_id = $1`, p.ID)
			}
			before := state()
			var a answer
			w.cross(t, p.ID, func() { b.do(t, http.MethodDelete, "/sessions/others", nil).want(t, 204, "") }, func() { a = op(t, other, p, pending) })
			a.want(t, 401, "unauthenticated")
			if state() != before || !b.alive(t) || w.sessions(t, p.ID) != 1 {
				t.Error("an ended session changed something")
			}
			if n := w.failures(t, p.ID.String()) + w.failures(t, here+" "+p.Email); n != 0 {
				t.Errorf("%d attempts counted, want none", n)
			}
			if n := one[int](t, w, "SELECT count(*) FROM outbox_events WHERE data->>'subject_user_id' = $1", p.ID.String()); n != 1 {
				t.Errorf("%d events, want only the recovery code of the preparation", n)
			}
		})
	}
}

// Todas as operações de credencial na mesma conta. A repetição de db.InTx esconderia um impasse nas respostas; o
// contador do banco não.
func TestLockOrder(t *testing.T) {
	w := start(t)
	w.pool["worker"] = w.Pool(t, db.Config{Role: "core_worker", MaxConns: 2})
	boss := coretest.Admin(t, w.PG)

	type account struct {
		p       *coretest.Person
		pending []byte
	}
	names := []string{"step-up", "wrong step-up", "password", "start", "start, recovery", "confirm", "turn off", "end others", "log out", "submit", "revoke"}
	ops := map[string]func(b *browser, a account) answer{
		"step-up":         func(b *browser, a account) answer { return b.stepUp(t, code(a.p.TOTPSecret, 0)) },
		"wrong step-up":   func(b *browser, a account) answer { return b.stepUp(t, wrong(a.p.TOTPSecret)) },
		"password":        func(b *browser, a account) answer { return b.changePassword(t, a.p.Password, anotherPassword) },
		"start":           func(b *browser, a account) answer { return b.begin(t, a.p.Password, code(a.p.TOTPSecret, 1)) },
		"start, recovery": func(b *browser, a account) answer { return b.begin(t, a.p.Password, a.p.RecoveryCodes[0]) },
		"confirm":         func(b *browser, a account) answer { return b.confirm(t, code(a.pending, 0)) },
		"turn off":        func(b *browser, _ account) answer { return b.turnOff(t) },
		"end others":      func(b *browser, _ account) answer { return b.do(t, http.MethodDelete, "/sessions/others", nil) },
		"log out":         func(b *browser, _ account) answer { return b.do(t, http.MethodDelete, "/sessions/current", nil) },
		"submit": func(b *browser, a account) answer { // de uma sessão que espera o código
			w.exec(t, "UPDATE sessions SET stage = 'password' WHERE token_hash = sha256($1)", []byte(b.cookie("flowbank_app")))
			return b.submit(t, a.p.RecoveryCodes[1])
		},
		"revoke": func(_ *browser, a account) answer { w.act(t, "revoke_sessions", a.p, boss); return answer{status: 204} },
	}

	t.Run("every pair at once", func(t *testing.T) {
		before := w.deadlocks(t)
		for _, shared := range []bool{true, false} { // na mesma sessão, ou em duas
			var pairs [][2]string
			for i, one := range names {
				for _, other := range names[i:] {
					if one != "log out" || other != "log out" { // sair não trava users, e já tem o seu teste
						pairs = append(pairs, [2]string{one, other})
					}
				}
			}
			together(4, func(lane int) {
				for i := lane; i < len(pairs); i += 4 {
					a := account{p: w.protected(t)}
					ip := fmt.Sprintf("10.13.%d.%d", lane, i)
					b := [2]*browser{w.browser(t, "app", ip), w.browser(t, "app", ip)}
					w.fullSession(t, b[0], a.p.ID, 0)
					a.pending, _, _ = credential.NewTOTP(a.p.Email)
					sealed, err := credential.SealTOTP(coretest.MFAKey, a.p.ID, a.pending)
					must(t, err)
					w.exec(t, "UPDATE second_factors SET pending_ciphertext = $2, pending_expires_at = now() + interval '10 minutes' WHERE user_id = $1", a.p.ID, sealed)
					if shared {
						b[1].set("flowbank_app", b[0].cookie("flowbank_app"))
					} else {
						w.fullSession(t, b[1], a.p.ID, 0)
					}
					var answers [2]answer
					var finished atomic.Int32
					w.holdWhile(t, a.p.ID, func(holder uint32) { // as outras filas também esperam por travas: contam só as desta pessoa
						for deadline := time.Now().Add(3 * time.Second); int32(w.behind(t, holder))+finished.Load() < 2; time.Sleep(2 * time.Millisecond) { //nolint:gosec // no máximo 2
							if time.Now().After(deadline) {
								t.Errorf("%v did not reach the account", pairs[i])
								return
							}
						}
					}, func() {
						together(2, func(n int) { answers[n] = ops[pairs[i][n]](b[n], a); finished.Add(1) })
					})
					for n, a := range answers {
						if a.status >= 500 || a.status == 0 {
							t.Errorf("%v: %s answered %d %s", pairs[i], pairs[i][n], a.status, a.raw)
						}
					}
				}
			})
		}
		if after := w.deadlocks(t); after != before {
			t.Errorf("%d deadlocks", after-before)
		}
	})

	t.Run("everything mixed", func(t *testing.T) {
		before := w.deadlocks(t)
		var mu sync.Mutex
		p := w.protected(t)
		password, secret, done := p.Password, p.TOTPSecret, map[string]int{}
		now := func() (string, []byte) { mu.Lock(); defer mu.Unlock(); return password, secret }
		tally := func(name string, a answer, changed func()) {
			mu.Lock()
			defer mu.Unlock()
			if a.status >= 500 {
				t.Errorf("%s answered %d %s", name, a.status, a.raw)
			}
			if a.status < 300 {
				done[name]++
				if changed != nil {
					changed()
				}
			}
		}
		kinds := []string{"log in", "submit", "password", "start", "confirm", "step-up", "log out", "end others", "revoke"}
		// Pelo menos 5 s, e até cada operação ter dado certo 2 vezes; em uma máquina ocupada, demora mais.
		ctx, stop := context.WithTimeout(t.Context(), 30*time.Second)
		defer stop()
		time.AfterFunc(5*time.Second, func() {
			for ; ctx.Err() == nil; time.Sleep(50 * time.Millisecond) {
				mu.Lock()
				enough := !slices.ContainsFunc(kinds, func(name string) bool { return done[name] < 2 })
				mu.Unlock()
				if enough {
					stop()
				}
			}
		})
		var all sync.WaitGroup
		all.Go(func() { // sem isto, a mistura pararia no primeiro código repetido ou no quinto errado
			for ; ctx.Err() == nil; time.Sleep(20 * time.Millisecond) {
				w.exec(t, "UPDATE second_factors SET last_used_step = 0 WHERE user_id = $1", p.ID)
				w.exec(t, "DELETE FROM auth_counters WHERE bucket = 'second_factor:' || $1", p.ID.String())
			}
		})
		all.Go(func() {
			for ; ctx.Err() == nil; time.Sleep(50 * time.Millisecond) {
				if err := identity.Clean(t.Context(), w.pool["worker"]); err != nil {
					t.Error(err)
				}
			}
		})
		for lane := range 3 {
			all.Go(func() {
				for i := 0; ctx.Err() == nil; i++ {
					b := w.browser(t, "app", fmt.Sprintf("10.14.%d.%d", lane, i%250))
					pw, key := now()
					a := b.login(t, p.Email, pw)
					tally("log in", a, nil)
					if a.status != 200 {
						continue
					}
					a = b.submit(t, code(key, rand.Int64N(2))) //nolint:gosec // só mistura as operações
					tally("submit", a, nil)
					if a.status != 200 {
						continue
					}
					switch rand.N(12) { //nolint:gosec // só mistura; as que calculam senha são as que mais perdem a sessão no caminho: vão mais vezes
					case 0, 1, 2, 3, 4:
						next := fmt.Sprint(anotherPassword, lane, i)
						tally("password", b.changePassword(t, pw, next), func() { password = next })
					case 5, 6, 7, 8:
						a := b.begin(t, pw, code(key, 1))
						tally("start", a, nil)
						if a.status == 200 {
							fresh := a.secret(t)
							tally("confirm", b.confirm(t, code(fresh, 0)), func() { secret = fresh })
						}
					case 9:
						tally("step-up", b.stepUp(t, code(key, 1)), nil)
						tally("log out", b.do(t, http.MethodDelete, "/sessions/current", nil), nil)
					case 10:
						tally("end others", b.do(t, http.MethodDelete, "/sessions/others", nil), nil)
					case 11:
						w.act(t, "revoke_sessions", p, boss)
						tally("revoke", answer{status: 204}, nil)
					}
				}
			})
		}
		all.Wait()
		t.Logf("done: %v", done)
		for _, name := range kinds {
			if done[name] < 2 {
				t.Errorf("%s hardly ever worked, and the mixture proves nothing about it", name)
			}
		}
		if after := w.deadlocks(t); after != before {
			t.Errorf("%d deadlocks", after-before)
		}
	})
}

// O processo morre com o código já gasto na transação. Antes do COMMIT, nada fica; depois dele, o código não vale mais,
// mesmo que ninguém tenha recebido a resposta.
func TestCodeCrash(t *testing.T) {
	pg := testkit.Postgres(t, "core")
	w := &world{PG: pg, handler: map[string]http.Handler{}}
	api := coretest.Process(t, pg, "api")
	target, err := url.Parse(api.URL)
	must(t, err)
	gateway := httputil.NewSingleHostReverseProxy(target)
	gateway.Transport = api.Client.Transport
	gateway.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, _ error) { w.WriteHeader(http.StatusBadGateway) }
	w.handler["app"] = gateway
	api.Ready(t)

	w.exec(t, `CREATE FUNCTION wait_here() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER AS
		$$ BEGIN PERFORM pg_advisory_xact_lock_shared(4242); RETURN NULL; END $$`)
	type try struct {
		p     *coretest.Person
		b     *browser
		typed string
		send  func(x *try) answer
	}
	for name, tc := range map[string]struct {
		kind  string
		lasts bool // o COMMIT já tinha sido pedido
	}{"before the COMMIT": {"TRIGGER %s AFTER UPDATE ON %s", false}, "during the COMMIT": {"CONSTRAINT TRIGGER %s AFTER UPDATE ON %s DEFERRABLE INITIALLY DEFERRED", true}} {
		t.Run(name, func(t *testing.T) {
			submit := func(x *try) answer { return x.b.submit(t, x.typed) }
			tries := map[string]*try{"log in": {send: submit}, "log in with a recovery code": {send: submit},
				"step-up": {send: func(x *try) answer { return x.b.stepUp(t, x.typed) }},
				"start":   {send: func(x *try) answer { return x.b.begin(t, x.p.Password, x.typed) }},
				"confirm": {send: func(x *try) answer { return x.b.confirm(t, x.typed) }}}
			for name, x := range tries {
				x.p = w.protected(t)
				x.b = w.half(t, "app", "", x.p)
				if name != "log in" && name != "log in with a recovery code" {
					x.b.submit(t, x.p.RecoveryCodes[9]).want(t, 200, "")
				}
				x.typed = code(x.p.TOTPSecret, 0)
				switch name {
				case "log in with a recovery code":
					x.typed = x.p.RecoveryCodes[0]
				case "confirm":
					x.typed = code(x.b.begin(t, x.p.Password, x.p.RecoveryCodes[8]).secret(t), 0)
				}
			}
			for _, table := range []string{"second_factors", "recovery_codes"} {
				w.exec(t, "CREATE "+fmt.Sprintf(tc.kind, "wait_"+table, table)+" FOR EACH ROW EXECUTE FUNCTION wait_here()")
			}
			gate, err := w.Owner.Acquire(t.Context())
			must(t, err)
			defer gate.Release()
			_, err = gate.Exec(t.Context(), "SELECT pg_advisory_lock(4242)")
			must(t, err)

			var all sync.WaitGroup
			for name, x := range tries {
				all.Go(func() {
					if a := x.send(x); a.status != http.StatusBadGateway {
						t.Errorf("%s answered %d %s to a dead client", name, a.status, a.raw)
					}
				})
			}
			w.waitForLocks(t, len(tries))
			api.Kill(t)
			all.Wait()
			_, err = gate.Exec(t.Context(), "SELECT pg_advisory_unlock(4242)")
			must(t, err)
			for deadline := time.Now().Add(5 * time.Second); one[int](t, w, "SELECT count(*) FROM pg_stat_activity WHERE usename = 'core_api'") > 0; time.Sleep(5 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("the connections of the dead process are still open")
				}
			}
			for _, table := range []string{"second_factors", "recovery_codes"} {
				w.exec(t, "DROP TRIGGER wait_"+table+" ON "+table)
			}
			api.Restart(t)
			api.Ready(t)

			for name, x := range tries {
				if !tc.lasts {
					if a := x.send(x); a.status != 200 {
						t.Errorf("%s: undone, but the same code is refused: %d %s", name, a.status, a.raw)
					}
					continue
				}
				if name == "log in" || name == "log in with a recovery code" || name == "step-up" { // o token mudou, e ninguém soube do novo
					if a := x.send(x); a.status != 401 || a.code != "unauthenticated" {
						t.Errorf("%s: the old token still works: %d %s", name, a.status, a.raw)
					}
				}
				if a := w.half(t, "app", "", x.p).submit(t, x.typed); a.status != 401 || a.code != "invalid_code" {
					t.Errorf("%s: the code worked again: %d %s", name, a.status, a.raw)
				}
			}
		})
	}
}
