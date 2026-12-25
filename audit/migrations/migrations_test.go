package migrations_test

import (
	"errors"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5/pgconn"

	"flowbank/audit/migrations"
	"flowbank/internal/pgtest"
)

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != code {
		t.Fatalf("got %v, want SQLSTATE %s", err, code)
	}
}

func TestAuditMigration(t *testing.T) {
	db := pgtest.Start(t, "../../deploy/postgres-audit/init.sh", "audit", "audit_owner", "audit_app")

	src, err := iofs.New(migrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	m, err := migrate.NewWithSourceInstance("iofs", src, db.URL("pgx5", "audit_owner"))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Up(); err != nil {
		t.Fatalf("migrate as audit_owner: %v", err)
	}
	if srcErr, dbErr := m.Close(); srcErr != nil || dbErr != nil {
		t.Fatal(srcErr, dbErr)
	}

	owner, app := db.Connect(t, "audit_owner"), db.Connect(t, "audit_app")

	var plain int
	err = owner.QueryRow(t.Context(), `SELECT count(*) FROM pg_roles WHERE rolname IN ('audit_owner', 'audit_app')
		AND NOT (rolsuper OR rolcreaterole OR rolcreatedb OR rolbypassrls OR rolreplication)`).Scan(&plain)
	if err != nil || plain != 2 {
		t.Fatalf("%d plain roles, %v; want 2", plain, err)
	}
	var memberships int
	err = owner.QueryRow(t.Context(), `SELECT count(*) FROM pg_auth_members
		WHERE pg_get_userbyid(member) LIKE 'audit\_%'`).Scan(&memberships)
	if err != nil || memberships != 0 {
		t.Fatalf("%d inherited roles, %v; want 0", memberships, err)
	}
	var databaseOwner string
	err = owner.QueryRow(t.Context(),
		`SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname = current_database()`).Scan(&databaseOwner)
	if err != nil || databaseOwner != "audit_owner" {
		t.Fatalf("owner %q, %v", databaseOwner, err)
	}

	if _, err := app.Exec(t.Context(), `INSERT INTO journal (position, event_id, type, body, received_at, prev_hash, hash)
		VALUES (1, 'e1', 't', '{}', now(), decode(repeat('00', 32), 'hex'), decode(repeat('01', 32), 'hex'))`); err != nil {
		t.Fatalf("audit_app cannot write the journal: %v", err)
	}
	_, err = app.Exec(t.Context(), `UPDATE journal SET body = 'x'`)
	wantCode(t, err, "42501")
	// Nem o dono reescreve o diário: quem recusa é o gatilho.
	_, err = owner.Exec(t.Context(), `UPDATE journal SET body = 'x'`)
	wantCode(t, err, "23000")
}
