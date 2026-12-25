package sqlite_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"flowbank/pkg/platform/sqlite"
)

const schema = `CREATE TABLE owners (id TEXT PRIMARY KEY) STRICT;
CREATE TABLE things (id INTEGER PRIMARY KEY, owner TEXT NOT NULL REFERENCES owners, cents INTEGER NOT NULL) STRICT;
INSERT INTO owners VALUES ('a');`

func open(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sqlite.Open(t.Context(), path, schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestEveryConnectionIsConfigured(t *testing.T) {
	db := open(t, filepath.Join(t.TempDir(), "a file?with#odd%20name.db"))
	for i := range 3 { // presas ao mesmo tempo, são três conexões diferentes
		c, err := db.Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close() }()
		for pragma, want := range map[string]string{"foreign_keys": "1", "journal_mode": "wal", "busy_timeout": "5000", "synchronous": "2"} {
			var got string
			if err := c.QueryRowContext(t.Context(), "PRAGMA "+pragma).Scan(&got); err != nil || got != want {
				t.Errorf("connection %d: %s = %q, %v; want %q", i, pragma, got, err, want)
			}
		}
		if _, err := c.ExecContext(t.Context(), "INSERT INTO things (owner, cents) VALUES ('nobody', 1)"); err == nil || !strings.Contains(err.Error(), "FOREIGN KEY") {
			t.Errorf("connection %d: got %v, want a foreign key error", i, err)
		}
	}
	if _, err := db.ExecContext(t.Context(), "INSERT INTO things (owner, cents) VALUES ('a', 1.5)"); err == nil {
		t.Error("a STRICT table took 1.5 as cents")
	}
}

func TestSchemaIsAppliedOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	if err := open(t, path).Close(); err != nil { // quem cria o arquivo é um processo só
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 { // o serviço e um comando do operador podem abri-lo ao mesmo tempo
		wg.Go(func() {
			db, err := sqlite.Open(t.Context(), path, schema)
			if err != nil {
				t.Error(err)
				return
			}
			if _, err := db.ExecContext(t.Context(), "INSERT INTO things (owner, cents) VALUES ('a', 1)"); err != nil {
				t.Error(err)
			}
			_ = db.Close()
		})
	}
	wg.Wait()
	var owners, things int
	if err := open(t, path).QueryRowContext(t.Context(), "SELECT (SELECT count(*) FROM owners), (SELECT count(*) FROM things)").Scan(&owners, &things); err != nil || owners != 1 || things != 8 {
		t.Errorf("%d owners and %d things, %v; want 1 and 8", owners, things, err)
	}
}

func TestBrokenSchemaLeavesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	if db, err := sqlite.Open(t.Context(), path, "CREATE TABLE owners (id TEXT) STRICT; CREATE TABEL x;"); err == nil {
		_ = db.Close()
		t.Fatal("no error")
	}
	open(t, path) // a tabela da tentativa anterior a impediria
}

func TestWritersWaitForEachOther(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	db := open(t, path)
	if _, err := db.ExecContext(t.Context(), "INSERT INTO things VALUES (1, 'a', 0)"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 10 {
				if err := addOne(t.Context(), db); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	var cents int64
	if err := db.QueryRowContext(t.Context(), "SELECT cents FROM things WHERE id = 1").Scan(&cents); err != nil || cents != 80 {
		t.Errorf("cents = %d, %v; want 80", cents, err)
	}
}

// addOne lê antes de gravar: em uma transação comum, duas leriam o mesmo valor e uma falharia sem esperar.
func addOne(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var cents int64
	if err := tx.QueryRowContext(ctx, "SELECT cents FROM things WHERE id = 1").Scan(&cents); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE things SET cents = ? WHERE id = 1", cents+1); err != nil {
		return err
	}
	return tx.Commit()
}

func TestErrorDoesNotRepeatAPassword(t *testing.T) {
	if _, err := sqlite.Open(t.Context(), "/none/user:hunter2@host/x.db", schema); err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("got %v", err)
	}
}

func TestRefuses(t *testing.T) {
	dir := t.TempDir()
	text, newer := filepath.Join(dir, "text"), filepath.Join(dir, "newer.db")
	if err := os.WriteFile(text, []byte(strings.Repeat("not a database ", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := open(t, newer).ExecContext(t.Context(), "PRAGMA user_version = 99"); err != nil {
		t.Fatal(err)
	}
	for path, reason := range map[string]string{filepath.Join(dir, "none", "x.db"): "unable to open", dir: "unable to open", text: "not a database", newer: "versão 99"} {
		if db, err := sqlite.Open(t.Context(), path, schema); err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), reason) {
			t.Errorf("got %v, want an error with %s and %q", err, path, reason)
			if err == nil {
				_ = db.Close()
			}
		}
	}
}
