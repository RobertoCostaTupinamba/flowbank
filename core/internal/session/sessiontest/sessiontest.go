// Package sessiontest sobe o banco do core, migrado e com os papéis reais, para os testes de sessão, HTTP e
// administradores.
package sessiontest

import (
	"net/http"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5" // registra o esquema pgx5
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"flowbank/core/internal/session"
	"flowbank/core/migrations"
	"flowbank/internal/pgtest"
	"flowbank/pkg/platform/db"
)

// DB é o banco no ar. Owner entra como core_owner, que não passa pelas políticas de linha.
type DB struct {
	Owner  *pgxpool.Pool
	server *pgtest.Server
}

// Start também aponta SECRETS_DIR para os segredos deste banco.
func Start(t *testing.T) *DB {
	t.Helper()
	_, here, _, _ := runtime.Caller(0)
	script := filepath.Join(filepath.Dir(here), "../../../../deploy/postgres-core/init.sh")
	d := &DB{server: pgtest.Start(t, script, "flowbank", "core_owner", "core_api", "core_admin", "core_worker", "core_auditor")}
	source, err := iofs.New(migrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	m, err := migrate.NewWithSourceInstance("iofs", source, d.server.URL("pgx5", "core_owner"))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Up(); err != nil {
		t.Fatal(err)
	}
	if sourceErr, dbErr := m.Close(); sourceErr != nil || dbErr != nil {
		t.Fatal(sourceErr, dbErr)
	}
	d.server.Secrets(t)
	d.Owner = d.Pool(t, "core_owner")
	return d
}

// Pool abre um conjunto de conexões com o papel, como faz o processo.
func (d *DB) Pool(t *testing.T, role string) *pgxpool.Pool {
	t.Helper()
	p, err := db.Open(t.Context(), db.Config{Host: d.server.Addr(), Database: "flowbank", Role: role})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

// AddUser cria uma pessoa com e-mail sorteado. role é "customer" ou "admin".
func (d *DB) AddUser(t *testing.T, role string) (id uuid.UUID) {
	t.Helper()
	if err := d.Owner.QueryRow(t.Context(), `INSERT INTO users (role, email, display_name, password_hash)
		VALUES ($1, gen_random_uuid() || '@example.com', 'Teste', '!') RETURNING id`, role).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// Login cria uma pessoa e uma sessão dela no público pedido, "app" ou "admin", e devolve o cookie.
func (d *DB) Login(t *testing.T, audience, stage string) *http.Cookie {
	t.Helper()
	user := d.AddUser(t, map[string]string{"app": "customer", "admin": "admin"}[audience])
	var token string
	if err := db.InTx(t.Context(), d.Owner, func(tx pgx.Tx) (err error) {
		token, err = session.Create(t.Context(), tx, user, 0, audience, stage, false)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return session.Cookie(audience, token)
}
