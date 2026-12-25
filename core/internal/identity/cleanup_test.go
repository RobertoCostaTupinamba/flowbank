package identity_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"flowbank/core/internal/coretest"
	"flowbank/core/internal/identity"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/testkit"
)

// addAged grava contadores e sessões de idades diferentes, e diz pelo nome quais devem sobrar.
func addAged(t *testing.T, pg *testkit.PG, customer, admin uuid.UUID) (kept []string) {
	t.Helper()
	add := func(sql, name string, args ...any) {
		_, err := pg.Owner.Exec(t.Context(), sql, append([]any{name}, args...)...)
		must(t, err)
		if strings.HasPrefix(name, "kept") {
			kept = append(kept, name)
		}
	}
	for name, age := range map[string]string{"kept counter, 59 minutes": "59 minutes", "counter, 61 minutes": "61 minutes"} {
		for _, audience := range []string{"app", "admin"} {
			add("INSERT INTO auth_counters (bucket, audience, window_started_at) VALUES ($1, $2, now() - $3::text::interval)", name+" "+audience, audience, age)
		}
	}
	for name, tc := range map[string]struct {
		audience   string
		who        uuid.UUID
		idle, left string
	}{
		"kept app, 29 minutes idle":   {"app", customer, "29 minutes", "1 hour"},
		"app, 31 minutes idle":        {"app", customer, "31 minutes", "1 hour"},
		"kept admin, 14 minutes idle": {"admin", admin, "14 minutes", "1 hour"},
		"admin, 16 minutes idle":      {"admin", admin, "16 minutes", "1 hour"},
		"app, over":                   {"app", customer, "0", "-1 minute"},
		"admin, over":                 {"admin", admin, "0", "-1 minute"},
	} {
		add(`INSERT INTO sessions (token_hash, user_id, audience, stage, last_seen_at, expires_at)
			VALUES (convert_to(rpad($1, 32), 'UTF8'), $2, $3, 'full', now() - $4::text::interval, now() + $5::text::interval)`,
			name, tc.who, tc.audience, tc.idle, tc.left)
	}
	slices.Sort(kept)
	return kept
}

// aged devolve os nomes do que addAged gravou e continua no banco.
func aged(t *testing.T, pg *testkit.PG) []string {
	t.Helper()
	rows, err := pg.Owner.Query(t.Context(), `SELECT bucket FROM auth_counters WHERE bucket LIKE '%counter,%'
		UNION ALL SELECT rtrim(convert_from(token_hash, 'UTF8')) FROM sessions WHERE token_hash LIKE '%, %'::bytea`)
	must(t, err)
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	must(t, err)
	slices.Sort(names)
	return names
}

// deadlocks fecha as conexões de w antes de ler, porque cada uma só entrega as suas contagens de vez em quando ou no fim.
func (w *world) deadlocks(t *testing.T) int {
	t.Helper()
	for _, pool := range w.pool {
		pool.Reset()
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if one[int](t, w, "SELECT count(*) FROM pg_stat_activity WHERE usename IN ('core_api', 'core_admin', 'core_worker')") == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a connection of the test is still open")
		}
	}
	return one[int](t, w, "SELECT deadlocks FROM pg_stat_database WHERE datname = current_database()")
}

func TestCleanup(t *testing.T) {
	w := start(t)
	w.pool["worker"] = w.Pool(t, db.Config{Role: "core_worker", MaxConns: 8})

	t.Run("only what expired", func(t *testing.T) {
		want := addAged(t, w.PG, coretest.Customer(t, w.PG).ID, coretest.Admin(t, w.PG).ID)
		must(t, identity.Clean(t.Context(), w.pool["worker"]))
		if got := aged(t, w.PG); !slices.Equal(got, want) {
			t.Errorf("left %q, want %q", got, want)
		}
	})

	t.Run("what was renewed after being read stays", func(t *testing.T) {
		w.exec(t, "DELETE FROM sessions")
		w.exec(t, "DELETE FROM auth_counters")
		p, b := coretest.Customer(t, w.PG), w.browser(t, "app", "10.8.0.1")
		w.fullSession(t, b, p.ID, 0)
		w.exec(t, "INSERT INTO auth_counters (audience, bucket) VALUES ('app', 'x')")
		for age, renew := range map[string]string{
			"UPDATE sessions SET last_seen_at = now() - interval '1 hour'":            "UPDATE sessions SET last_seen_at = clock_timestamp()",
			"UPDATE auth_counters SET window_started_at = now() - interval '2 hours'": "UPDATE auth_counters SET window_started_at = clock_timestamp()",
		} {
			w.exec(t, age)
			tx, err := w.Owner.Begin(t.Context())
			must(t, err)
			_, err = tx.Exec(t.Context(), renew)
			must(t, err)
			done := make(chan error, 1)
			go func() { done <- identity.Clean(t.Context(), w.pool["worker"]) }()
			w.waitForLocks(t, 1)
			must(t, tx.Commit(t.Context()))
			must(t, <-done)
		}
		if !b.alive(t) || one[int](t, w, "SELECT count(*) FROM auth_counters WHERE bucket = 'x'") != 1 {
			t.Error("the cleanup erased something in use")
		}
	})

	// Presa em uma linha, a limpeza não pode segurar nenhuma outra. Segurando, fecharia um círculo com quem entra.
	t.Run("one lock at a time", func(t *testing.T) {
		p, b := coretest.Customer(t, w.PG), w.browser(t, "app", "10.8.0.2")
		for name, tc := range map[string]struct {
			rows, hold string
			work       func(t *testing.T)
		}{
			"counters": {`TRUNCATE auth_counters; INSERT INTO auth_counters (audience, bucket, window_started_at) SELECT 'app', b, now() - interval '2 hours'
				FROM unnest(ARRAY['login_ip:10.8.0.2', 'login_ip_email:10.8.0.2 ` + p.Email + `', 'held']) b`,
				"SELECT FROM auth_counters WHERE bucket = 'held' FOR UPDATE", func(t *testing.T) { b.login(t, p.Email, p.Password).want(t, 200, "") }},
			"sessions": {`TRUNCATE sessions; INSERT INTO sessions (token_hash, user_id, audience, stage, expires_at)
				SELECT sha256(n::text::bytea), '` + p.ID.String() + `', 'app', 'full', now() - interval '1 minute' FROM generate_series(1, 2) n`,
				"SELECT FROM sessions WHERE token_hash = sha256('2') FOR UPDATE", func(t *testing.T) {
					w.exec(t, "DELETE FROM sessions WHERE token_hash = sha256('1')") // espera se a limpeza a segurar
				}},
		} {
			w.exec(t, tc.rows)
			tx, err := w.Owner.Begin(t.Context())
			must(t, err)
			_, err = tx.Exec(t.Context(), tc.hold)
			must(t, err)
			done := make(chan error, 1)
			go func() { done <- identity.Clean(t.Context(), w.pool["worker"]) }()
			w.waitForLocks(t, 1)
			began := time.Now()
			tc.work(t)
			if took := time.Since(began); took > 2*time.Second {
				t.Errorf("%s: waited %v for the cleanup", name, took)
			}
			select {
			case err := <-done:
				t.Errorf("%s: the cleanup was not waiting: %v", name, err)
				done <- err
			default:
			}
			must(t, tx.Rollback(t.Context()))
			must(t, <-done)
		}
	})

	// cleaning limpa sem parar enquanto work roda.
	cleaning := func(t *testing.T, work func()) {
		t.Helper()
		ctx, stop := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			for ctx.Err() == nil {
				if err := identity.Clean(t.Context(), w.pool["worker"]); err != nil {
					done <- err
					return
				}
			}
			done <- nil
		}()
		work()
		stop()
		must(t, <-done)
	}

	t.Run("against 40 log ins", func(t *testing.T) {
		emails := w.people(t, "clean", anotherPassword, 40)
		before := w.deadlocks(t)
		for round := range 3 {
			w.exec(t, "DELETE FROM auth_counters")
			// Os dois contadores de cada login estão vencidos, em ordem contrária à de quem entra.
			w.exec(t, `INSERT INTO auth_counters (audience, bucket, window_started_at)
				SELECT 'app', b, now() - interval '2 hours' FROM unnest($1::text[]) WITH ORDINALITY e (email, n),
				       unnest(ARRAY['login_ip:10.8.1.' || n, 'login_ip_email:10.8.1.' || n || ' ' || email]) b ORDER BY n DESC`, emails)
			answers := make([]answer, len(emails))
			cleaning(t, func() {
				together(len(emails), func(i int) {
					answers[i] = w.browser(t, "app", fmt.Sprintf("10.8.1.%d", i+1)).login(t, emails[i], anotherPassword)
				})
			})
			if in := count(answers, 200, ""); in != len(emails) {
				t.Errorf("round %d: %d of %d got in", round, in, len(emails))
			}
		}
		if after := w.deadlocks(t); after != before {
			t.Errorf("%d deadlocks", after-before)
		}
	})

	t.Run("against changes of password", func(t *testing.T) {
		before := w.deadlocks(t)
		people, browsers := make([]*coretest.Person, 8), make([]*browser, 8)
		for i := range people {
			people[i], browsers[i] = coretest.Customer(t, w.PG), w.browser(t, "app", fmt.Sprintf("10.8.2.%d", i))
			w.fullSession(t, browsers[i], people[i].ID, 0)
		}
		stale := func(who uuid.UUID) { // sessões vencidas, que a troca e a limpeza querem apagar
			if _, err := w.Owner.Exec(t.Context(), `INSERT INTO sessions (token_hash, user_id, audience, stage, expires_at)
				SELECT sha256(gen_random_uuid()::text::bytea), $1, 'app', 'full', now() - interval '1 minute' FROM generate_series(1, 30)`, who); err != nil {
				t.Error(err)
			}
		}
		cleaning(t, func() {
			together(len(people), func(i int) {
				password := people[i].Password
				for n := range 3 {
					stale(people[i].ID)
					next := fmt.Sprint(anotherPassword, n)
					if a := browsers[i].changePassword(t, password, next); a.status != 204 {
						t.Errorf("got %d %s", a.status, a.raw)
						return
					}
					password = next
				}
			})
		})
		if after := w.deadlocks(t); after != before {
			t.Errorf("%d deadlocks", after-before)
		}
	})
}
