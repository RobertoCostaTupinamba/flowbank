package session_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"flowbank/core/internal/session"
	"flowbank/core/internal/session/sessiontest"
	"flowbank/pkg/platform/db"
)

type fixture struct {
	*sessiontest.DB
	pool map[string]*pgxpool.Pool // por público
}

func inTx(t *testing.T, p *pgxpool.Pool, fn func(pgx.Tx) error) {
	t.Helper()
	if err := db.InTx(t.Context(), p, fn); err != nil {
		t.Fatal(err)
	}
}

func (f fixture) create(t *testing.T, user uuid.UUID, audience, stage string, strong bool) (token string) {
	t.Helper()
	inTx(t, f.pool[audience], func(tx pgx.Tx) (err error) {
		token, err = session.Create(t.Context(), tx, user, f.epoch(t, user), audience, stage, strong)
		return err
	})
	return token
}

func (f fixture) epoch(t *testing.T, user uuid.UUID) (epoch int32) {
	t.Helper()
	if err := f.Owner.QueryRow(t.Context(), "SELECT browser_epoch FROM users WHERE id = $1", user).Scan(&epoch); err != nil {
		t.Fatal(err)
	}
	return epoch
}

func (f fixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := f.Owner.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func (f fixture) sessions(t *testing.T, user uuid.UUID) (n int) {
	t.Helper()
	if err := f.Owner.QueryRow(t.Context(), "SELECT count(*) FROM sessions WHERE user_id = $1", user).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (f fixture) authenticate(t *testing.T, audience, token string) session.Session {
	t.Helper()
	s, err := session.Authenticate(t.Context(), f.pool[audience], audience, token)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (f fixture) refused(t *testing.T, audience, token string) {
	t.Helper()
	if _, err := session.Authenticate(t.Context(), f.pool[audience], audience, token); !errors.Is(err, session.ErrStale) {
		t.Errorf("got %v, want ErrStale", err)
	}
}

func TestSession(t *testing.T) {
	database := sessiontest.Start(t)
	f := fixture{database, map[string]*pgxpool.Pool{
		"app": database.Pool(t, "core_api"), "admin": database.Pool(t, "core_admin")}}

	t.Run("the database keeps only the hash", func(t *testing.T) {
		user := f.AddUser(t, "customer")
		token := f.create(t, user, "app", "full", true)
		raw, err := base64.RawURLEncoding.DecodeString(token)
		if err != nil || len(raw) != 32 {
			t.Fatalf("token %q with %d bytes, %v; want 32", token, len(raw), err)
		}
		if again := f.create(t, user, "app", "full", true); again == token {
			t.Error("two sessions share a token")
		}
		hash := sha256.Sum256([]byte(token))
		s := f.authenticate(t, "app", token)
		if s.UserID != user || s.Audience != "app" || s.Stage != "full" || s.TokenHash != hash {
			t.Errorf("got %+v", s)
		}
		if s.StrongAuthAt == nil || time.Since(*s.StrongAuthAt).Abs() > time.Minute {
			t.Errorf("StrongAuthAt = %v, want now", s.StrongAuthAt)
		}
		if s := f.authenticate(t, "app", f.create(t, user, "app", "password", false)); s.Stage != "password" || s.StrongAuthAt != nil {
			t.Errorf("got %+v, want password without a strong authentication", s)
		}
	})

	for _, tc := range []struct {
		audience, role, idle, total string
	}{
		{"app", "customer", "30 minutes", "12 hours"},
		{"admin", "admin", "15 minutes", "8 hours"},
	} {
		t.Run(tc.audience+" deadlines", func(t *testing.T) {
			token := f.create(t, f.AddUser(t, tc.role), tc.audience, "full", false)
			hash := sha256.Sum256([]byte(token))
			move := func(column, by string) {
				t.Helper()
				f.exec(t, "UPDATE sessions SET "+column+" = "+column+" - $2::text::interval WHERE token_hash = $1", hash[:], by)
			}
			move("last_seen_at", tc.idle)
			move("last_seen_at", "-10 seconds")
			f.authenticate(t, tc.audience, token)
			move("last_seen_at", "10 seconds") // o uso acima renovou o prazo
			f.authenticate(t, tc.audience, token)
			move("last_seen_at", tc.idle)
			f.refused(t, tc.audience, token)
			f.exec(t, "UPDATE sessions SET last_seen_at = clock_timestamp() WHERE token_hash = $1", hash[:])
			move("expires_at", tc.total)
			move("expires_at", "-10 seconds")
			f.authenticate(t, tc.audience, token)
			move("expires_at", "10 seconds") // o uso não renova o prazo total
			f.refused(t, tc.audience, token)
		})
	}

	t.Run("audiences never mix", func(t *testing.T) {
		customer := f.create(t, f.AddUser(t, "customer"), "app", "full", true)
		admin := f.create(t, f.AddUser(t, "admin"), "admin", "full", true)
		f.refused(t, "admin", customer)
		f.refused(t, "app", admin)
		// Mesmo para quem enxerga todas as linhas.
		if _, err := session.Authenticate(t.Context(), f.Owner, "admin", customer); !errors.Is(err, session.ErrStale) {
			t.Errorf("got %v, want ErrStale", err)
		}
		for audience, role := range map[string]string{"app": "admin", "admin": "customer"} {
			err := db.InTx(t.Context(), f.pool[audience], func(tx pgx.Tx) error {
				_, err := session.Create(t.Context(), tx, f.AddUser(t, role), 0, audience, "full", false)
				return err
			})
			if !errors.Is(err, session.ErrStale) {
				t.Errorf("%s session for a %s: got %v, want ErrStale", audience, role, err)
			}
		}
	})

	t.Run("rotate", func(t *testing.T) {
		user := f.AddUser(t, "customer")
		old := f.create(t, user, "app", "password", false)
		s := f.authenticate(t, "app", old)
		rotate := func(stage string, strong bool) (token string) {
			t.Helper()
			inTx(t, f.pool["app"], func(tx pgx.Tx) (err error) {
				token, err = session.Rotate(t.Context(), tx, s, stage, strong)
				return err
			})
			return token
		}
		token := rotate("full", true)
		f.refused(t, "app", old)
		s = f.authenticate(t, "app", token)
		if s.UserID != user || s.Stage != "full" || s.StrongAuthAt == nil || f.sessions(t, user) != 1 {
			t.Fatalf("got %+v in %d sessions", s, f.sessions(t, user))
		}
		strong := *s.StrongAuthAt
		if s = f.authenticate(t, "app", rotate("full", false)); s.StrongAuthAt == nil || !s.StrongAuthAt.Equal(strong) {
			t.Errorf("StrongAuthAt = %v, want the previous %v", s.StrongAuthAt, strong)
		}
		// O prazo total é o da entrada: trocar o token não o estende.
		var total time.Duration
		if err := f.Owner.QueryRow(t.Context(), "SELECT expires_at - created_at FROM sessions WHERE user_id = $1", user).Scan(&total); err != nil ||
			(total-12*time.Hour).Abs() > time.Second {
			t.Errorf("total = %v, %v; want 12h", total, err)
		}
	})

	t.Run("recent code", func(t *testing.T) {
		s := f.authenticate(t, "app", f.create(t, f.AddUser(t, "customer"), "app", "full", false))
		recent := func() (ok bool, err error) {
			err = db.InTx(t.Context(), f.pool["app"], func(tx pgx.Tx) (err error) {
				ok, err = session.RecentCode(t.Context(), tx, s)
				return err
			})
			return ok, err
		}
		want := func(name string, want bool) {
			t.Helper()
			if ok, err := recent(); err != nil || ok != want {
				t.Errorf("%s: got %v, %v; want %v", name, ok, err, want)
			}
		}
		want("no code", false)
		for age, ok := range map[string]bool{"0 seconds": true, "4 minutes 59 seconds": true, "5 minutes 1 second": false} {
			f.exec(t, "UPDATE sessions SET strong_auth_at = clock_timestamp() - $2::text::interval WHERE token_hash = $1", s.TokenHash[:], age)
			want(age, ok)
		}

		// A transação pode ter esperado pelas contas: vale o relógio de agora, não o do começo dela.
		inTx(t, f.pool["app"], func(tx pgx.Tx) error {
			f.exec(t, "UPDATE sessions SET strong_auth_at = now() - interval '4 minutes 59 seconds' WHERE token_hash = $1", s.TokenHash[:])
			if _, err := tx.Exec(t.Context(), "SELECT pg_sleep(1.5)"); err != nil {
				return err
			}
			if ok, err := session.RecentCode(t.Context(), tx, s); err != nil || ok {
				t.Errorf("after a wait: got %v, %v; want false", ok, err)
			}
			return nil
		})

		// Exatamente no limite, os dois prazos valem. Só com o relógio parado se chega lá: o do teste, em public, passa na
		// frente do de pg_catalog.
		f.exec(t, "CREATE FUNCTION public.clock_timestamp() RETURNS timestamptz LANGUAGE sql AS $$ SELECT timestamptz '2100-01-01 12:00Z' $$")
		defer f.exec(t, "DROP FUNCTION public.clock_timestamp()")
		for _, tc := range []struct {
			name, strong, expires string
			ok                    bool
			err                   error
		}{
			{"both on the limit", "11:55:00", "12:00:00", true, nil},
			{"code just over", "11:54:59.999999", "12:00:00", false, nil},
			{"session just over", "11:59:00", "11:59:59.999999", false, session.ErrStale},
		} {
			f.exec(t, "UPDATE sessions SET strong_auth_at = ('2100-01-01 ' || $2 || 'Z')::timestamptz, expires_at = ('2100-01-01 ' || $3 || 'Z')::timestamptz WHERE token_hash = $1",
				s.TokenHash[:], tc.strong, tc.expires)
			err := db.InTx(t.Context(), f.pool["app"], func(tx pgx.Tx) error {
				if _, err := tx.Exec(t.Context(), "SET LOCAL search_path = public, pg_catalog"); err != nil {
					return err
				}
				ok, err := session.RecentCode(t.Context(), tx, s)
				if ok != tc.ok {
					t.Errorf("%s: got %v, want %v", tc.name, ok, tc.ok)
				}
				return err
			})
			if !errors.Is(err, tc.err) {
				t.Errorf("%s: got %v, want %v", tc.name, err, tc.err)
			}
		}
	})

	// A operação e o encerramento da mesma sessão ao mesmo tempo, cada um na sua conexão.
	for name, end := range map[string]func(tx pgx.Tx, s, other session.Session) error{
		"Revoke": func(tx pgx.Tx, s, _ session.Session) error { return session.Revoke(t.Context(), tx, s) },
		"Rotate": func(tx pgx.Tx, s, _ session.Session) error {
			_, err := session.Rotate(t.Context(), tx, s, "full", true)
			return err
		},
		"RevokeOthers": func(tx pgx.Tx, _, other session.Session) error { return session.RevokeOthers(t.Context(), tx, other) },
	} {
		type answer struct {
			ok  bool
			err error
		}
		start := func(t *testing.T) (s, other session.Session, operate func() chan answer) {
			user := f.AddUser(t, "customer")
			s = f.authenticate(t, "app", f.create(t, user, "app", "full", true))
			other = f.authenticate(t, "app", f.create(t, user, "app", "full", false))
			return s, other, func() chan answer {
				done := make(chan answer, 1)
				go func() {
					var a answer
					a.err = db.InTx(t.Context(), f.pool["app"], func(tx pgx.Tx) (err error) {
						a.ok, err = session.RecentCode(t.Context(), tx, s)
						return err
					})
					done <- a
				}()
				return done
			}
		}
		t.Run("recent code, "+name+" first", func(t *testing.T) {
			s, other, operate := start(t)
			var done chan answer
			inTx(t, f.pool["app"], func(tx pgx.Tx) error {
				if err := end(tx, s, other); err != nil {
					return err
				}
				done = operate()
				f.waitForLock(t)
				return nil
			})
			if a := <-done; a.ok || !errors.Is(a.err, session.ErrStale) {
				t.Errorf("got %+v, want ErrStale", a)
			}
		})
		t.Run("recent code before "+name, func(t *testing.T) {
			s, other, _ := start(t)
			ended := make(chan error, 1)
			inTx(t, f.pool["app"], func(tx pgx.Tx) error {
				if ok, err := session.RecentCode(t.Context(), tx, s); err != nil || !ok {
					t.Errorf("got %v, %v; want true", ok, err)
				}
				go func() {
					ended <- db.InTx(t.Context(), f.pool["app"], func(tx pgx.Tx) error { return end(tx, s, other) })
				}()
				f.waitForLock(t)
				// O que gravar uma transação ainda pede a users, pela chave estrangeira: não pode fechar um círculo.
				if _, err := tx.Exec(t.Context(), "SELECT FROM users WHERE id = $1 FOR KEY SHARE", s.UserID); err != nil {
					return err
				}
				select {
				case err := <-ended:
					t.Errorf("ended before the operation: %v", err)
					ended <- err
				default:
				}
				return nil
			})
			if err := <-ended; err != nil {
				t.Error(err)
			}
		})
		// O encerramento desiste. O que vale é a hora em que a espera acabou.
		for _, tc := range []struct {
			name, change string
			want         answer
		}{
			{"gives up", "", answer{true, nil}},
			{"gives up after the code expired", "strong_auth_at = clock_timestamp() - interval '4 minutes 59.5 seconds'", answer{false, nil}},
			{"gives up after the session expired", "expires_at = clock_timestamp() + interval '0.5 seconds'", answer{false, session.ErrStale}},
		} {
			t.Run("recent code, "+name+" "+tc.name, func(t *testing.T) {
				s, other, operate := start(t)
				if tc.change != "" {
					f.exec(t, "UPDATE sessions SET "+tc.change+" WHERE token_hash = $1", s.TokenHash[:])
				}
				gaveUp := errors.New("gave up")
				var done chan answer
				if err := db.InTx(t.Context(), f.pool["app"], func(tx pgx.Tx) error {
					if err := end(tx, s, other); err != nil {
						return err
					}
					done = operate()
					f.waitForLock(t)
					if tc.change != "" {
						time.Sleep(700 * time.Millisecond)
					}
					return gaveUp
				}); !errors.Is(err, gaveUp) {
					t.Error(err)
				}
				if a := <-done; a.ok != tc.want.ok || !errors.Is(a.err, tc.want.err) {
					t.Errorf("got %+v, want %+v", a, tc.want)
				}
			})
		}
	}

	t.Run("an ended session changes nothing", func(t *testing.T) {
		user := f.AddUser(t, "customer")
		token := f.create(t, user, "app", "full", false)
		s := f.authenticate(t, "app", token)
		inTx(t, f.pool["app"], func(tx pgx.Tx) error { return session.Revoke(t.Context(), tx, s) })
		f.refused(t, "app", token)
		other := f.create(t, user, "app", "full", false)
		for name, change := range map[string]func(pgx.Tx) error{
			"Rotate":       func(tx pgx.Tx) error { _, err := session.Rotate(t.Context(), tx, s, "full", true); return err },
			"RevokeOthers": func(tx pgx.Tx) error { return session.RevokeOthers(t.Context(), tx, s) },
		} {
			if err := db.InTx(t.Context(), f.pool["app"], change); !errors.Is(err, session.ErrStale) {
				t.Errorf("%s: got %v, want ErrStale", name, err)
			}
		}
		f.authenticate(t, "app", other)
		if got := f.epoch(t, user); got != 0 {
			t.Errorf("browser_epoch = %d, want 0", got)
		}
		f.staleRevoke(t, s)
	})

	t.Run("logout crosses a rotate", func(t *testing.T) {
		s := f.authenticate(t, "app", f.create(t, f.AddUser(t, "customer"), "app", "full", false))
		var token string
		inTx(t, f.pool["app"], func(tx pgx.Tx) (err error) {
			token, err = session.Rotate(t.Context(), tx, s, "full", true)
			return err
		})
		f.staleRevoke(t, s)
		f.authenticate(t, "app", token) // a saída não aconteceu, e quem chamou precisa saber
	})

	for audience, role := range map[string]string{"app": "customer", "admin": "admin"} {
		t.Run(audience+" revokes the others", func(t *testing.T) {
			user, stranger := f.AddUser(t, role), f.AddUser(t, role)
			mine, other, foreign := f.create(t, user, audience, "full", false), f.create(t, user, audience, "password", false), f.create(t, stranger, audience, "full", false)
			s := f.authenticate(t, audience, mine)
			inTx(t, f.pool[audience], func(tx pgx.Tx) error { return session.RevokeOthers(t.Context(), tx, s) })
			f.authenticate(t, audience, mine)
			f.refused(t, audience, other)
			f.authenticate(t, audience, foreign)
			if got := f.epoch(t, user); got != 1 {
				t.Errorf("browser_epoch = %d, want 1", got)
			}
			if got := f.epoch(t, stranger); got != 0 {
				t.Errorf("browser_epoch of someone else = %d, want 0", got)
			}
			// Quem troca a credencial encerra as outras e depois troca o próprio token, na mesma transação.
			var token string
			inTx(t, f.pool[audience], func(tx pgx.Tx) (err error) {
				if err = session.RevokeOthers(t.Context(), tx, s); err == nil {
					token, err = session.Rotate(t.Context(), tx, s, "full", true)
				}
				return err
			})
			f.authenticate(t, audience, token)
		})
	}

	// O login leu o hash da senha e o contador; antes de gravar a sessão, algo mudou.
	for name, tc := range map[string]struct {
		role, audience string
		change         func(ctx context.Context, tx pgx.Tx, user uuid.UUID, s session.Session) error
	}{
		"password changed": {"customer", "app", func(ctx context.Context, tx pgx.Tx, user uuid.UUID, s session.Session) error {
			if _, err := tx.Exec(ctx, "UPDATE users SET password_hash = 'new' WHERE id = $1", user); err != nil {
				return err
			}
			return session.RevokeOthers(ctx, tx, s)
		}},
		"others ended": {"customer", "app", func(ctx context.Context, tx pgx.Tx, _ uuid.UUID, s session.Session) error {
			return session.RevokeOthers(ctx, tx, s)
		}},
		"administrator removed": {"admin", "admin", func(ctx context.Context, tx pgx.Tx, user uuid.UUID, _ session.Session) error {
			_, err := tx.Exec(ctx, "SELECT remove_admin($1)", user)
			return err
		}},
	} {
		pool := f.pool[tc.audience]
		changer := pool
		if tc.audience == "admin" {
			changer = f.Owner // quem remove é o terminal
		}
		start := func(t *testing.T) (user uuid.UUID, change func(pgx.Tx) error, login func(context.Context, pgx.Tx) (string, error)) {
			user = f.AddUser(t, tc.role)
			s := f.authenticate(t, tc.audience, f.create(t, user, tc.audience, "full", false))
			epoch := f.epoch(t, user)
			return user, func(tx pgx.Tx) error { return tc.change(t.Context(), tx, user, s) },
				func(ctx context.Context, tx pgx.Tx) (string, error) {
					return session.Create(ctx, tx, user, epoch, tc.audience, "full", false)
				}
		}
		t.Run(name+" before the login is recorded", func(t *testing.T) {
			_, change, login := start(t)
			inTx(t, changer, change)
			err := db.InTx(t.Context(), pool, func(tx pgx.Tx) error { _, err := login(t.Context(), tx); return err })
			if !errors.Is(err, session.ErrStale) {
				t.Errorf("got %v, want ErrStale", err)
			}
		})
		t.Run(name+" while the login is recorded", func(t *testing.T) {
			_, change, login := start(t)
			done := make(chan error, 1)
			inTx(t, changer, func(tx pgx.Tx) error {
				if err := change(tx); err != nil {
					return err
				}
				go func() {
					done <- db.InTx(t.Context(), pool, func(tx pgx.Tx) error { _, err := login(t.Context(), tx); return err })
				}()
				f.waitForLock(t)
				return nil
			})
			if err := <-done; !errors.Is(err, session.ErrStale) {
				t.Errorf("got %v, want ErrStale", err)
			}
		})
		t.Run(name+" after the login is recorded", func(t *testing.T) {
			_, change, login := start(t)
			done := make(chan error, 1)
			var token string
			inTx(t, pool, func(tx pgx.Tx) (err error) {
				if token, err = login(t.Context(), tx); err != nil {
					return err
				}
				go func() { done <- db.InTx(t.Context(), changer, change) }()
				f.waitForLock(t)
				return nil
			})
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			f.refused(t, tc.audience, token)
		})
	}

	// Quem envia o código espera a troca de credencial que já começou, mesmo antes de ela chegar às sessões.
	t.Run("rotate waits for a credential change", func(t *testing.T) {
		user := f.AddUser(t, "customer")
		s := f.authenticate(t, "app", f.create(t, user, "app", "password", false))
		done := make(chan error, 1)
		inTx(t, f.Owner, func(tx pgx.Tx) error {
			if _, err := tx.Exec(t.Context(), "UPDATE users SET browser_epoch = browser_epoch + 1 WHERE id = $1", user); err != nil {
				return err
			}
			go func() {
				done <- db.InTx(t.Context(), f.pool["app"], func(tx pgx.Tx) error {
					_, err := session.Rotate(t.Context(), tx, s, "full", true)
					return err
				})
			}()
			f.waitForLock(t)
			_, err := tx.Exec(t.Context(), "DELETE FROM sessions WHERE user_id = $1", user)
			return err
		})
		if err := <-done; !errors.Is(err, session.ErrStale) {
			t.Errorf("got %v, want ErrStale", err)
		}
	})

	t.Run("two sessions end each other", func(t *testing.T) {
		for range 20 {
			user := f.AddUser(t, "customer")
			tokens := []string{f.create(t, user, "app", "full", false), f.create(t, user, "app", "full", false)}
			errs := make([]chan error, 2)
			start := make(chan struct{})
			for i, token := range tokens {
				s := f.authenticate(t, "app", token)
				errs[i] = make(chan error, 1)
				go func() {
					<-start
					// Sem InTx, que refaria um deadlock em silêncio.
					errs[i] <- pgx.BeginFunc(t.Context(), f.pool["app"], func(tx pgx.Tx) error {
						if err := session.RevokeOthers(t.Context(), tx, s); err != nil {
							return err
						}
						_, err := session.Rotate(t.Context(), tx, s, "full", false)
						return err
					})
				}()
			}
			close(start)
			a, b := <-errs[0], <-errs[1]
			if (a == nil) == (b == nil) || (a != nil && !errors.Is(a, session.ErrStale)) || (b != nil && !errors.Is(b, session.ErrStale)) {
				t.Fatalf("got %v and %v, want one success and one ErrStale", a, b)
			}
			if n, epoch := f.sessions(t, user), f.epoch(t, user); n != 1 || epoch != 1 {
				t.Fatalf("%d sessions and browser_epoch %d, want 1 and 1", n, epoch)
			}
		}
	})
}

func (f fixture) staleRevoke(t *testing.T, s session.Session) {
	t.Helper()
	err := db.InTx(t.Context(), f.pool["app"], func(tx pgx.Tx) error { return session.Revoke(t.Context(), tx, s) })
	if !errors.Is(err, session.ErrStale) {
		t.Errorf("Revoke: got %v, want ErrStale", err)
	}
}

// waitForLock espera alguém ficar preso em uma trava. É o que prova que as duas transações se cruzaram.
func (f fixture) waitForLock(t *testing.T) {
	t.Helper()
	for deadline := time.Now().Add(1500 * time.Millisecond); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		var waiting bool
		if err := f.Owner.QueryRow(t.Context(), `SELECT EXISTS (SELECT FROM pg_locks WHERE NOT granted)`).Scan(&waiting); err != nil {
			t.Error(err)
			return
		}
		if waiting {
			return
		}
	}
	t.Error("no transaction waited for the other")
}

func TestCookie(t *testing.T) {
	for value, secure := range map[string]bool{"": true, "true": true, "false": false, "no": true} {
		t.Setenv("COOKIE_SECURE", value)
		for _, audience := range []string{"app", "admin"} {
			c := session.Cookie(audience, "token")
			if c.Name != "flowbank_"+audience || c.Value != "token" || c.Path != "/" || !c.HttpOnly ||
				c.SameSite != http.SameSiteStrictMode || c.Domain != "" || c.Secure != secure {
				t.Errorf("COOKIE_SECURE=%q: %v", value, c)
			}
		}
	}
	if c := session.Cookie("app", ""); c.MaxAge >= 0 {
		t.Errorf("the cookie without a token does not expire at once: %v", c)
	}
}

func TestFrom(t *testing.T) {
	if _, ok := session.From(t.Context()); ok {
		t.Error("found a session in an empty context")
	}
	want := session.Session{UserID: uuid.New(), Audience: "app"}
	if got, ok := session.From(session.NewContext(t.Context(), want)); !ok || got != want {
		t.Errorf("got %+v, %v", got, ok)
	}
}
