package testkit_test

import (
	"database/sql"
	"os"
	"testing"

	"flowbank/pkg/testkit"
)

func TestSQLiteHasSchemaAndRealSettings(t *testing.T) {
	for service, table := range map[string]string{"provider": "charges", "risk": "alerts"} {
		db, path := testkit.SQLite(t, service)
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s: %v", service, err)
		}
		var rows int
		if err := db.QueryRowContext(t.Context(), "SELECT count(*) FROM "+table).Scan(&rows); err != nil || rows != 0 {
			t.Errorf("%s: %d rows, %v; want an empty table", service, rows, err)
		}
		// Valem para toda conexão do conjunto, não só para a primeira.
		var held []*sql.Conn
		for range 3 {
			c, err := db.Conn(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			held = append(held, c)
			var keys int
			var journal string
			if err := c.QueryRowContext(t.Context(), "SELECT * FROM pragma_foreign_keys, pragma_journal_mode").Scan(&keys, &journal); err != nil {
				t.Fatal(err)
			}
			if keys != 1 || journal != "wal" {
				t.Errorf("%s: foreign_keys = %d, journal_mode = %s; want 1 and wal", service, keys, journal)
			}
		}
		for _, c := range held {
			_ = c.Close()
		}
	}
}
