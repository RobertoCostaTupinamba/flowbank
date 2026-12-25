package testkit

import (
	"database/sql"
	"net/url"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite" // o driver "sqlite"

	provider "flowbank/provider/schema"
	risk "flowbank/risk/schema"
)

var sqliteSchemas = map[string]string{"provider": provider.SQL, "risk": risk.SQL}

// SQLite cria o arquivo de "provider" ou "risk" em uma pasta do teste, com o esquema aplicado, chaves estrangeiras
// e WAL. path serve para abri-lo de novo, como depois de uma queda.
func SQLite(t *testing.T, service string) (db *sql.DB, path string) {
	t.Helper()
	schema, ok := sqliteSchemas[service]
	if !ok {
		t.Fatalf("testkit: serviço %q sem SQLite", service)
	}
	path = filepath.Join(t.TempDir(), service+".db")
	address := url.URL{Scheme: "file", Path: path, RawQuery: "_foreign_keys=on&_journal_mode=wal&_busy_timeout=3000"}
	db, err := sql.Open("sqlite", address.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.ExecContext(t.Context(), schema); err != nil {
		t.Fatalf("esquema de %s: %v", service, err)
	}
	return db, path
}
