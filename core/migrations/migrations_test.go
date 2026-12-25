package migrations_test

import (
	"context"
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"flowbank/core/migrations"
	"flowbank/internal/pgtest"
)

func wantDenied(t *testing.T, err error) {
	t.Helper()
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "42501" {
		t.Fatalf("got %v, want SQLSTATE 42501", err)
	}
}

func TestCoreMigration(t *testing.T) {
	db := pgtest.Start(t, "../../deploy/postgres-core/init.sh", "flowbank",
		"core_owner", "core_api", "core_admin", "core_worker", "core_auditor")

	src, err := iofs.New(migrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	m, err := migrate.NewWithSourceInstance("iofs", src, db.URL("pgx5", "core_owner"))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Up(); err != nil {
		t.Fatalf("migrate as core_owner: %v", err)
	}
	if srcErr, dbErr := m.Close(); srcErr != nil || dbErr != nil {
		t.Fatal(srcErr, dbErr)
	}

	t.Run("roles have no special powers", func(t *testing.T) {
		rows, err := db.Connect(t, "core_owner").Query(t.Context(), `SELECT rolname FROM pg_roles
			WHERE rolname LIKE 'core\_%' AND NOT (rolsuper OR rolcreaterole OR rolcreatedb OR rolbypassrls OR rolreplication)`)
		if err != nil {
			t.Fatal(err)
		}
		plain, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil || len(plain) != 5 {
			t.Fatalf("plain roles: %v, %v; want 5", plain, err)
		}
		var memberships int
		err = db.Connect(t, "core_owner").QueryRow(t.Context(), `SELECT count(*) FROM pg_auth_members
			WHERE pg_get_userbyid(member) LIKE 'core\_%'`).Scan(&memberships)
		if err != nil || memberships != 0 {
			t.Fatalf("%d inherited roles, %v; want 0", memberships, err)
		}
	})

	t.Run("core_owner owns the database", func(t *testing.T) {
		var owner string
		err := db.Connect(t, "core_owner").QueryRow(t.Context(),
			`SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname = current_database()`).Scan(&owner)
		if err != nil || owner != "core_owner" {
			t.Fatalf("owner %q, %v", owner, err)
		}
	})

	// Todas as funções de trava, e não só as conhecidas: uma versão nova do PostgreSQL pode trazer outra.
	t.Run("each role runs only its lock function", func(t *testing.T) {
		rows, err := db.Connect(t, "core_owner").Query(t.Context(), `
			SELECT r.rolname || ' ' || CASE WHEN r.rolname = 'core_owner' THEN 'all' ELSE f.oid::regprocedure::text END
			  FROM pg_roles r, pg_proc f
			 WHERE r.rolname LIKE 'core\_%' AND f.proname LIKE '%advisory%' AND has_function_privilege(r.oid, f.oid, 'EXECUTE')
			 GROUP BY 1, r.rolname
			HAVING r.rolname <> 'core_owner' OR count(*) = (SELECT count(*) FROM pg_proc WHERE proname LIKE '%advisory%')
			 ORDER BY 1`)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		want := []string{"core_api pg_advisory_xact_lock(bigint)", "core_owner all", "core_worker pg_try_advisory_lock(integer,integer)"}
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("got  %v, %v\nwant %v", got, err, want)
		}
	})

	t.Run("a role cannot take every connection", func(t *testing.T) {
		owner := db.Connect(t, "core_owner")
		rows, err := owner.Query(t.Context(), `SELECT rolname::text, rolconnlimit FROM pg_roles WHERE rolname LIKE 'core\_%'`)
		if err != nil {
			t.Fatal(err)
		}
		limits, role, limit := map[string]int{}, "", 0
		if _, err := pgx.ForEachRow(rows, []any{&role, &limit}, func() error { limits[role] = limit; return nil }); err != nil {
			t.Fatal(err)
		}
		if want := map[string]int{"core_owner": -1, "core_api": 42, "core_admin": 20, "core_worker": 20, "core_auditor": 10}; !maps.Equal(limits, want) {
			t.Errorf("limits %v, want %v", limits, want)
		}
		var free int
		if err := owner.QueryRow(t.Context(), `SELECT current_setting('max_connections')::int - current_setting('superuser_reserved_connections')::int
			- current_setting('reserved_connections')::int`).Scan(&free); err != nil {
			t.Fatal(err)
		}
		if sum := limits["core_api"] + limits["core_admin"] + limits["core_worker"] + limits["core_auditor"]; sum >= free {
			t.Errorf("the limits add up to %d of %d: nothing is left for core_owner", sum, free)
		}

		for opened := 0; ; opened++ {
			c, err := pgx.Connect(t.Context(), db.URL("postgres", "core_auditor"))
			if err != nil {
				var pg *pgconn.PgError
				if !errors.As(err, &pg) || pg.Code != "53300" || opened > 10 {
					t.Errorf("core_auditor stopped at %d connections with %v", opened, err)
				}
				break
			}
			defer func() { _ = c.Close(context.Background()) }()
		}
		db.Connect(t, "core_worker")
	})

	// O que entra na fila tem de conseguir sair dela: o primeiro evento recusado pelo Go ou pelo broker para todos.
	t.Run("events that could not leave are refused", func(t *testing.T) {
		const trace = "4bf92f3577b34da6a3ce929d0e0e4736"
		for name, tc := range map[string]struct{ details, trace string }{
			"large details":     {`{"x": "` + strings.Repeat("x", 1_100_000) + `"}`, trace},
			"nested lists":      {strings.Repeat("[", 10_050) + strings.Repeat("]", 10_050), trace},
			"numbers that grow": {"[" + strings.Repeat("1e131000,", 8) + "1e131000]", trace},
			"large trace":       {`{}`, strings.Repeat("a", 1_100_000)},
			"short trace":       {`{}`, trace[1:]},
			"long trace":        {`{}`, trace + "0"},
			"uppercase trace":   {`{}`, strings.ToUpper(trace)},
			"trace with a line": {`{}`, trace + "\n"},
			"empty trace":       {`{}`, ""},
		} {
			_, err := db.Connect(t, "core_api").Exec(t.Context(), `SELECT record_security_event('login_failed', NULL, NULL, $1::jsonb, $2)`, tc.details, tc.trace)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != "23514" || pg.TableName != "outbox_events" {
				t.Errorf("%s: got %v, want a refusal by outbox_events", name, err)
			}
		}
	})

	t.Run("reconciliation finds nothing", func(t *testing.T) {
		query, err := os.ReadFile("reconciliation.sql")
		if err != nil {
			t.Fatal(err)
		}
		tx, err := db.Connect(t, "core_worker").BeginTx(t.Context(),
			pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
		if err != nil {
			t.Fatal(err)
		}
		rows, err := tx.Query(t.Context(), string(query))
		if err != nil {
			t.Fatal(err)
		}
		found := 0
		for rows.Next() {
			found++
		}
		if rows.Err() != nil || found != 0 {
			t.Fatalf("%d findings, %v", found, rows.Err())
		}
	})

	for _, role := range []string{"core_api", "core_admin", "core_worker"} {
		t.Run(role+" cannot change a balance", func(t *testing.T) {
			_, err := db.Connect(t, role).Exec(t.Context(), `UPDATE accounts SET balance_cents = 1`)
			wantDenied(t, err)
		})
	}

	t.Run("core_auditor reads only the exported views", func(t *testing.T) {
		c := db.Connect(t, "core_auditor")
		for _, view := range []string{"transactions_v1", "balances_v1", "checkpoints_v1", "published_v1"} {
			if _, err := c.Exec(t.Context(), `SELECT * FROM audit_export.`+view); err != nil {
				t.Errorf("%s: %v", view, err)
			}
		}
		_, err := c.Exec(t.Context(), `SELECT * FROM users`)
		wantDenied(t, err)
	})
}
