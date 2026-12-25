package messaging

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"flowbank/core/migrations"
	"flowbank/internal/natstest"
	"flowbank/internal/pgtest"
	"flowbank/pkg/platform/db"
)

// environment é o banco migrado e o broker com os fluxos, os dois reais.
type environment struct {
	pg     *pgtest.Server
	broker *natstest.Server
	owner  *pgx.Conn
}

func startAll(t *testing.T) environment {
	t.Helper()
	pg := pgtest.Start(t, "../../../deploy/postgres-core/init.sh", "flowbank",
		"core_owner", "core_api", "core_admin", "core_worker", "core_auditor")
	source, err := iofs.New(migrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	m, err := migrate.NewWithSourceInstance("iofs", source, pg.URL("pgx5", "core_owner"))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Up(); err != nil {
		t.Fatal(err)
	}
	if sourceErr, dbErr := m.Close(); sourceErr != nil || dbErr != nil {
		t.Fatal(sourceErr, dbErr)
	}
	broker := natstest.Start(t, natsConf)
	broker.Secrets(t, pg.Secrets(t))
	if err := Setup(t.Context(), dial(t, "nats-setup").js); err != nil {
		t.Fatal(err)
	}
	return environment{pg, broker, pg.Connect(t, "core_owner")}
}

func (e environment) pool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := db.Open(t.Context(), db.Config{Host: e.pg.Addr(), Database: "flowbank", Role: "core_worker", MaxConns: 8})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func (e environment) count(t *testing.T, query string, args ...any) (n int) {
	t.Helper()
	if err := e.owner.QueryRow(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// background executa run até stop ou o fim do teste, e confere que não terminou antes disso.
func background(t *testing.T, run func(context.Context) error) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context())) // o de t termina antes do Cleanup
	done := make(chan error, 1)
	go func() { done <- run(ctx) }()
	stopped := false
	stop = func() {
		if stopped {
			return
		}
		stopped = true
		select {
		case err := <-done:
			t.Errorf("ended by itself: %v", err)
			return
		default:
		}
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("returned %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("did not stop with its context")
		}
	}
	t.Cleanup(stop)
	return stop
}

func eventually(t *testing.T, limit time.Duration, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(limit); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not after %v", what, limit)
		}
	}
}
