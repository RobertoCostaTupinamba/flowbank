package migrations_test

import (
	"errors"
	"os"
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
