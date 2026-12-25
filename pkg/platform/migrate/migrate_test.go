package migrate_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"flowbank/internal/pgtest"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/platform/migrate"
)

func TestFailedMigration(t *testing.T) {
	server := pgtest.Start(t, "../../../deploy/postgres-audit/init.sh", "audit", "audit_owner", "audit_app")
	server.Secrets(t)
	config := db.Config{Host: server.Addr(), Database: "audit", Role: "audit_owner"}
	files := fstest.MapFS{
		"0001_init.up.sql": {Data: []byte("CREATE TABLE people (email text UNIQUE);\nINSERT INTO people VALUES ('ana@example.com');")},
		"0002_next.up.sql": {Data: []byte("SELECT 'first line';\nINSERT INTO people VALUES ('ana@example.com');")},
		"0003_last.up.sql": {Data: []byte("CREATE TABLE last (id int);")},
	}
	wants := func(err error, words ...string) {
		t.Helper()
		if err == nil {
			t.Fatal("no error")
		}
		for _, word := range words {
			if !strings.Contains(err.Error(), word) {
				t.Errorf("%q does not say %q", err, word)
			}
		}
		for _, leak := range []string{"first line", "INSERT", "ana@example.com", "Dirty", "force"} {
			if strings.Contains(err.Error(), leak) {
				t.Errorf("%q has %q", err, leak)
			}
		}
	}
	wants(migrate.Up(t.Context(), config, files), "migração 2", "people_email_key", "23505")
	for range 2 {
		wants(migrate.Up(t.Context(), config, files), "migração 2", "não se sabe se ela entrou; confira antes de rodar de novo", "docs/architecture/operacao.md#migração-interrompida")
	}

	if _, err := server.Connect(t, "audit_owner").Exec(t.Context(), "UPDATE schema_migrations SET version = 1, dirty = false"); err != nil {
		t.Fatal(err)
	}
	files["0002_next.up.sql"] = &fstest.MapFile{Data: []byte("SELECT 1;\nSELECT 1 +;")}
	wants(migrate.Up(t.Context(), config, files), "migração 2", "linha 2", "syntax error")
	// Um valor que não serve para o tipo vem no próprio motivo.
	if _, err := server.Connect(t, "audit_owner").Exec(t.Context(), "UPDATE schema_migrations SET version = 1, dirty = false"); err != nil {
		t.Fatal(err)
	}
	files["0002_next.up.sql"] = &fstest.MapFile{Data: []byte("SELECT 1;\nDO $$ BEGIN PERFORM 'ana@example.com'::text::int; END $$;")}
	wants(migrate.Up(t.Context(), config, files), "migração 2", "22P02")
}
