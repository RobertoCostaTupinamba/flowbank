package attempts_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"flowbank/core/internal/identity/attempts"
	"flowbank/core/internal/session/sessiontest"
	"flowbank/core/internal/web"
	"flowbank/pkg/platform/db"
)

// wantRefused confere o 429 e a espera.
func wantRefused(t *testing.T, err error, least, most time.Duration) {
	t.Helper()
	var p web.Problem
	if !errors.As(err, &p) || p.Status != 429 || p.Code != "rate_limited" || p.RetryAfter <= least || p.RetryAfter > most {
		t.Errorf("got %v and a wait of %v, want rate_limited and more than %v, up to %v", err, p.RetryAfter, least, most)
	}
}

// together faz n chamadas ao mesmo tempo e devolve os inícios de janela das aceitas e as recusas.
func together(n int, count func(i int) (time.Time, error)) (accepted []time.Time, refused []error) {
	var mu sync.Mutex
	var all sync.WaitGroup
	gate := make(chan struct{})
	for i := range n {
		all.Go(func() {
			<-gate
			start, err := count(i)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				refused = append(refused, err)
			} else {
				accepted = append(accepted, start)
			}
		})
	}
	close(gate)
	all.Wait()
	return accepted, refused
}

func TestCount(t *testing.T) {
	database := sessiontest.Start(t)
	app, admin := database.Pool(t, "core_api"), database.Pool(t, "core_admin")
	total := func(t *testing.T, where string, args ...any) (rows, failures int) {
		t.Helper()
		if err := database.Owner.QueryRow(t.Context(), "SELECT count(*), coalesce(sum(failures), 0) FROM auth_counters WHERE "+where, args...).Scan(&rows, &failures); err != nil {
			t.Fatal(err)
		}
		return rows, failures
	}
	// age faz a janela de who ter começado há d.
	age := func(t *testing.T, who string, d time.Duration) {
		t.Helper()
		if tag, err := database.Owner.Exec(t.Context(), "UPDATE auth_counters SET window_started_at = now() - $2::interval WHERE bucket LIKE '%:' || $1", who, d); err != nil || tag.RowsAffected() != 1 {
			t.Fatal(tag, err)
		}
	}

	t.Run("each limit holds against simultaneous calls", func(t *testing.T) {
		for name, tc := range map[string]struct {
			rule   attempts.Rule
			limit  int
			window time.Duration
		}{
			"login by IP and e-mail": {attempts.LoginByIPAndEmail, 5, time.Minute},
			"login by IP":            {attempts.LoginByIP, 30, time.Minute},
			"second factor":          {attempts.SecondFactor, 5, 5 * time.Minute},
			"registration":           {attempts.Registration, 30, time.Minute},
			"recipient lookup":       {attempts.RecipientLookup, 60, time.Minute},
			"customer lookup":        {attempts.CustomerLookup, 60, time.Minute},
		} {
			// O mesmo who em todos: um contador não pode somar no outro.
			accepted, refused := together(tc.limit+20, func(int) (time.Time, error) {
				return attempts.Count(t.Context(), app, "app", tc.rule, "same")
			})
			if len(accepted) != tc.limit || len(refused) != 20 {
				t.Errorf("%s: %d accepted and %d refused, want %d and 20", name, len(accepted), len(refused), tc.limit)
			}
			for _, err := range refused {
				wantRefused(t, err, tc.window-30*time.Second, tc.window)
			}
			for _, start := range accepted {
				// É assim que o desconto acha a janela em que somou.
				if rows, failures := total(t, "bucket LIKE '%:same' AND window_started_at = $1", start); rows != 1 || failures != tc.limit {
					t.Errorf("%s: the window start %v finds %d counters with %d, want 1 with %d", name, start, rows, failures, tc.limit)
				}
			}
		}
	})

	t.Run("the window turns", func(t *testing.T) {
		count := func(int) (time.Time, error) {
			return attempts.Count(t.Context(), app, "app", attempts.SecondFactor, "turn")
		}
		first, _ := together(5, count)
		age(t, "turn", 4*time.Minute+30*time.Second)
		_, err := count(0)
		wantRefused(t, err, 0, 30*time.Second)
		age(t, "turn", 5*time.Minute)
		accepted, refused := together(20, count)
		if len(accepted) != 5 || len(refused) != 15 {
			t.Fatalf("%d accepted and %d refused in the new window, want 5 and 15", len(accepted), len(refused))
		}
		for _, start := range accepted {
			if !start.Equal(accepted[0]) || start.Equal(first[0]) {
				t.Errorf("the new window started at %v and %v, the old one at %v", start, accepted[0], first[0])
			}
		}
	})

	t.Run("two counters in one transaction", func(t *testing.T) {
		login := func(ctx context.Context, email string) (byEmail time.Time, err error) {
			err = db.InTx(ctx, app, func(tx pgx.Tx) (err error) {
				if byEmail, err = attempts.Count(ctx, tx, "app", attempts.LoginByIPAndEmail, "ip "+email); err != nil {
					return err
				}
				_, err = attempts.Count(ctx, tx, "app", attempts.LoginByIP, "ip")
				return err
			})
			return byEmail, err
		}
		accepted, refused := together(40, func(i int) (time.Time, error) { return login(t.Context(), fmt.Sprint("person", i)) })
		if len(accepted) != 30 || len(refused) != 10 {
			t.Errorf("%d accepted and %d refused, want 30 and 10", len(accepted), len(refused))
		}
		for _, err := range refused {
			wantRefused(t, err, 0, time.Minute)
		}
		if rows, failures := total(t, "bucket LIKE '%:ip person%'"); rows != 30 || failures != 30 {
			t.Errorf("%d people with %d attempts, want 30 with 30: a refusal by IP counted against the person", rows, failures)
		}
		// Ao contrário: quem passou do limite da pessoa não soma no do IP.
		if _, err := database.Owner.Exec(t.Context(), "DELETE FROM auth_counters"); err != nil {
			t.Fatal(err)
		}
		together(20, func(int) (time.Time, error) { return login(t.Context(), "one") })
		if _, failures := total(t, "bucket LIKE '%:ip'"); failures != 5 {
			t.Errorf("the IP has %d attempts, want 5", failures)
		}
	})

	t.Run("checking does not count", func(t *testing.T) {
		check := func() error { return attempts.Check(t.Context(), app, "app", attempts.SecondFactor, "look") }
		for i := range 5 {
			if err := check(); err != nil {
				t.Fatalf("refused after %d attempts: %v", i, err)
			}
			if _, err := attempts.Count(t.Context(), app, "app", attempts.SecondFactor, "look"); err != nil {
				t.Fatalf("attempt %d: %v; checking counted", i, err)
			}
		}
		wantRefused(t, check(), 4*time.Minute, 5*time.Minute)
		age(t, "look", 4*time.Minute+30*time.Second)
		wantRefused(t, check(), 0, 30*time.Second)
		age(t, "look", 5*time.Minute)
		if err := check(); err != nil {
			t.Errorf("the window ended: got %v", err)
		}
	})

	t.Run("a discount only reaches its own window", func(t *testing.T) {
		count := func() time.Time {
			t.Helper()
			start, err := attempts.Count(t.Context(), app, "app", attempts.LoginByIP, "discount")
			if err != nil {
				t.Fatal(err)
			}
			return start
		}
		discount := func(start time.Time, want int) {
			t.Helper()
			if err := attempts.Discount(t.Context(), app, "app", attempts.LoginByIP, "discount", start); err != nil {
				t.Fatal(err)
			}
			if _, failures := total(t, "bucket LIKE '%:discount'"); failures != want {
				t.Errorf("%d attempts, want %d", failures, want)
			}
		}
		first := count()
		count()
		discount(first, 1)
		age(t, "discount", time.Minute)
		second := count()
		discount(first, 1) // a janela virou durante o cálculo da senha
		discount(second, 0)
		discount(second, 0) // a pessoa não ganha palpites a mais
	})

	t.Run("each role only counts for its own audience", func(t *testing.T) {
		for _, who := range []string{"new", "existing"} {
			if who == "existing" {
				for audience, pool := range map[string]attempts.Querier{"app": app, "admin": admin} {
					if start, err := attempts.Count(t.Context(), pool, audience, attempts.SecondFactor, who); err != nil || start.IsZero() {
						t.Fatalf("%s: got %v, %v", audience, start, err)
					}
				}
			}
			_, before := total(t, "bucket LIKE '%:' || $1", who)
			for audience, pool := range map[string]attempts.Querier{"admin": app, "app": admin} {
				_, err := attempts.Count(t.Context(), pool, audience, attempts.SecondFactor, who)
				var pg *pgconn.PgError
				if !errors.As(err, &pg) || pg.Code != "42501" {
					t.Errorf("%s: the other role gets %v, want a refusal by the database", audience, err)
				}
			}
			if _, after := total(t, "bucket LIKE '%:' || $1", who); after != before {
				t.Errorf("%s: %d attempts became %d", who, before, after)
			}
		}
	})
}
