package identity_test

import (
	"fmt"
	"net/http"
	"testing"

	"flowbank/core/internal/coretest"
)

// "Login que cruza com uma troca de credencial", com a senha já lida. À espera do código, é TestCodeCrossings.
func TestCrossings(t *testing.T) {
	w := start(t)
	const here, away = "10.7.0.1", "10.7.0.2" // de endereços diferentes, a troca não espera o contador do login

	boss := coretest.Admin(t, w.PG)
	run, wait := lanes(t)
	for name, tc := range map[string]struct {
		audience string
		factor   bool // o cliente já tem o segundo fator
		// change roda no navegador da própria pessoa, já dentro, e diz se a sessão dele continua.
		change func(t *testing.T, b *browser, p *coretest.Person) (stays bool)
	}{
		"the password changes": {"app", false, func(t *testing.T, b *browser, p *coretest.Person) bool {
			b.changePassword(t, p.Password, anotherPassword).want(t, 204, "")
			return true
		}},
		"the other sessions end": {"app", false, func(t *testing.T, b *browser, _ *coretest.Person) bool {
			b.do(t, http.MethodDelete, "/sessions/others", nil).want(t, 204, "")
			return true
		}},
		"an administrator ends the sessions": {"app", false, func(t *testing.T, _ *browser, p *coretest.Person) bool {
			w.act(t, "revoke_sessions", p, boss)
			return false
		}},
		"the second factor is turned on": {"app", false, func(t *testing.T, b *browser, p *coretest.Person) bool {
			b.confirm(t, code(b.begin(t, p.Password, "").secret(t), 0)).want(t, 200, "")
			return true
		}},
		"the device is replaced": {"app", true, func(t *testing.T, b *browser, p *coretest.Person) bool {
			b.confirm(t, code(b.begin(t, p.Password, code(p.TOTPSecret, 0)).secret(t), 0)).want(t, 200, "")
			return true
		}},
		"the second factor is turned off": {"app", true, func(t *testing.T, b *browser, _ *coretest.Person) bool {
			b.turnOff(t).want(t, 204, "")
			return true
		}},
		"two administrators erase the second factor": {"app", true, func(t *testing.T, _ *browser, p *coretest.Person) bool {
			w.eraseFactor(t, w.act(t, "reset_second_factor", p, boss), coretest.Admin(t, w.PG))
			return false
		}},
		"admin reset": {"admin", true, func(t *testing.T, _ *browser, p *coretest.Person) bool {
			w.adminReset(t, p)
			return false
		}},
		"an administrator changes the password": {"admin", true, func(t *testing.T, b *browser, p *coretest.Person) bool {
			b.changePassword(t, p.Password, anotherPassword).want(t, 204, "")
			return true
		}},
		"an administrator is removed": {"admin", true, func(t *testing.T, _ *browser, p *coretest.Person) bool {
			w.exec(t, "SELECT remove_admin($1)", p.ID)
			return false
		}},
	} {
		person := func(t *testing.T, away string) (*coretest.Person, *browser) {
			t.Helper()
			p := coretest.Customer(t, w.PG)
			switch {
			case tc.audience == "admin":
				p = coretest.Admin(t, w.PG)
			case tc.factor:
				p = w.protected(t)
			}
			b := w.browser(t, tc.audience, away)
			w.fullSession(t, b, p.ID, 0)
			return p, b
		}
		left := map[bool]int{true: 1, false: 0}

		run(name+" during the login", func(t *testing.T, here, away string) {
			p, b := person(t, away)
			waiting, release := w.park(t, tc.audience, here, p.Email)
			login, done := w.browser(t, tc.audience, here), make(chan answer, 1)
			go func() { done <- login.login(t, p.Email, p.Password) }()
			waiting() // já leu a senha antiga
			stays := tc.change(t, b, p)
			release()

			(<-done).want(t, 401, "invalid_credentials")
			if n := w.sessions(t, p.ID); n != left[stays] {
				t.Errorf("%d sessions left, want %d", n, left[stays])
			}
			if b.alive(t) != stays {
				t.Errorf("the session of who changed: alive %v, want %v", !stays, stays)
			}
			if email, ip := w.failures(t, here+" "+p.Email), w.failures(t, here); email != 1 || ip == 0 {
				t.Errorf("%d and %d attempts counted, want the login still counted", email, ip)
			}
			if failed, in := w.events(t, "login_failed", p.ID), w.events(t, "login_succeeded", p.ID); failed != 1 || in != 0 {
				t.Errorf("%d login_failed and %d login_succeeded, want 1 and 0", failed, in)
			}
		})

		run(name+" after the login", func(t *testing.T, here, away string) {
			p, b := person(t, away)
			login := w.browser(t, tc.audience, here)
			login.login(t, p.Email, p.Password).want(t, 200, "")
			stays := tc.change(t, b, p)
			login.do(t, http.MethodDelete, "/sessions/current", nil).want(t, 401, "unauthenticated")
			if n := w.sessions(t, p.ID); n != left[stays] || b.alive(t) != stays {
				t.Errorf("%d sessions left, want %d", n, left[stays])
			}
		})
	}

	wait()

	t.Run("the password changes while the session of the login is being written", func(t *testing.T) {
		p, b, login := coretest.Customer(t, w.PG), w.browser(t, "app", away), w.browser(t, "app", here)
		w.fullSession(t, b, p.ID, 0)
		tx, err := w.Owner.Begin(t.Context())
		must(t, err)
		defer func() { _ = tx.Rollback(t.Context()) }()
		_, err = tx.Exec(t.Context(), "LOCK TABLE outbox_events IN SHARE MODE") // segura o login entre a sessão e o COMMIT
		must(t, err)
		entered, changed := make(chan answer, 1), make(chan answer, 1)
		go func() { entered <- login.login(t, p.Email, p.Password) }()
		w.waitForLocks(t, 1)
		go func() { changed <- b.changePassword(t, p.Password, anotherPassword) }()
		w.waitForLocks(t, 2)
		must(t, tx.Rollback(t.Context()))
		(<-entered).want(t, 200, "")
		(<-changed).want(t, 204, "")
		if login.alive(t) || !b.alive(t) || w.sessions(t, p.ID) != 1 {
			t.Error("the session opened with the old password survived the change")
		}
	})

	// dentro de uma sessão encerrada enquanto o pedido era atendido
	t.Run("the session ends during the change of password", func(t *testing.T) {
		p, b, other := coretest.Customer(t, w.PG), w.browser(t, "app", away), w.browser(t, "app", here)
		w.fullSession(t, b, p.ID, 0)
		w.fullSession(t, other, p.ID, 0)
		before := one[string](t, w, "SELECT password_hash FROM users WHERE id = $1", p.ID)
		waiting, release := w.park(t, "app", here, p.Email)
		done := make(chan answer, 1)
		go func() { done <- other.changePassword(t, p.Password, anotherPassword) }()
		waiting()
		b.do(t, http.MethodDelete, "/sessions/others", nil).want(t, 204, "")
		release()
		(<-done).want(t, 401, "unauthenticated")
		if one[string](t, w, "SELECT password_hash FROM users WHERE id = $1", p.ID) != before || w.events(t, "password_changed", p.ID) != 0 || !b.alive(t) {
			t.Error("an ended session changed something")
		}
		if n := w.failures(t, here+" "+p.Email); n != 0 {
			t.Errorf("%d attempts counted, want none: the password was right", n)
		}
	})

	// Com a linha da pessoa presa até as duas esperarem, travar a sessão antes de users fecharia um círculo.
	t.Run("two changes of password in one session", func(t *testing.T) {
		before := w.deadlocks(t)
		p, b := coretest.Customer(t, w.PG), []*browser{w.browser(t, "app", here), w.browser(t, "app", away)}
		w.fullSession(t, b[0], p.ID, 0)
		b[1].set("flowbank_app", b[0].cookie("flowbank_app"))
		answers := make([]answer, 2)
		w.hold(t, p.ID, 2, func() {
			together(2, func(i int) { answers[i] = b[i].changePassword(t, p.Password, fmt.Sprint(anotherPassword, i)) })
		})
		if count(answers, 204, "") != 1 || count(answers, 401, "unauthenticated") != 1 {
			t.Errorf("got %d and %d, want 204 and 401", answers[0].status, answers[1].status)
		}
		if after := w.deadlocks(t); after != before {
			t.Errorf("%d deadlocks", after-before)
		}
	})

	t.Run("two sessions end the others at once", func(t *testing.T) {
		for range 10 {
			p := coretest.Customer(t, w.PG)
			b := []*browser{w.browser(t, "app", here), w.browser(t, "app", away)}
			for _, x := range b {
				w.fullSession(t, x, p.ID, 0)
			}
			answers := make([]answer, 2)
			// Os dois passam pela conferência da sessão antes de um deles agir.
			w.hold(t, p.ID, 2, func() {
				together(2, func(i int) { answers[i] = b[i].do(t, http.MethodDelete, "/sessions/others", nil) })
			})
			if count(answers, 204, "") != 1 || count(answers, 401, "unauthenticated") != 1 {
				t.Fatalf("got %d and %d, want 204 and 401", answers[0].status, answers[1].status)
			}
			for i, a := range answers {
				if b[i].alive(t) != (a.status == 204) {
					t.Errorf("%d: alive %v", a.status, a.status != 204)
				}
			}
		}
	})

	t.Run("10 log outs of one session", func(t *testing.T) {
		p, b := coretest.Customer(t, w.PG), w.browser(t, "app", here)
		w.fullSession(t, b, p.ID, 0)
		token, copies := b.cookie("flowbank_app"), make([]*browser, 10)
		for i := range copies {
			copies[i] = w.browser(t, "app", here)
			copies[i].set("flowbank_app", token)
		}
		answers := make([]answer, len(copies))
		together(len(copies), func(i int) { answers[i] = copies[i].do(t, http.MethodDelete, "/sessions/current", nil) })
		if out, refused := count(answers, 204, ""), count(answers, 401, "unauthenticated"); out != 1 || refused != 9 {
			t.Errorf("%d left and %d refused, want 1 and 9", out, refused)
		}
		for i, a := range answers {
			if a.status == 401 && copies[i].cookie("flowbank_app") != token {
				t.Error("a refused log out erased the cookie")
			}
		}
		if n := w.events(t, "logout", p.ID); n != 1 {
			t.Errorf("%d logout events, want 1", n)
		}
	})

}
