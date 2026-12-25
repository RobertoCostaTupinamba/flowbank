package schema_test

import (
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"

	"flowbank/provider/schema"
)

// A auditoria confere os depósitos pela data do pagamento: ela só existe em cobrança paga, e a devolução não a muda.
func TestSettlementDate(t *testing.T) {
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "provider.db")+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.ExecContext(t.Context(), schema.SQL); err != nil {
		t.Fatal(err)
	}
	const (
		pending  = `INSERT INTO charges (id, reference, page_token_hash, amount_cents, created_at, expires_at) VALUES ($1, $1, CAST($1 AS BLOB), 1500, '2026-12-24T18:00:00Z', '2026-12-25T18:00:00Z')`
		pay      = `UPDATE charges SET status = 'paid', payer_account_id = 'a', settled_at = '2026-12-24T19:00:00Z' WHERE id = $1`
		giveBack = `UPDATE charges SET status = 'returned' WHERE id = $1`
	)
	for _, tc := range []struct {
		name    string
		steps   []string // todos valem, menos o último quando refused
		refused bool
	}{
		{"paid and returned", []string{pay, giveBack}, false},
		{"declined", []string{`UPDATE charges SET status = 'declined' WHERE id = $1`}, false},
		{"expired", []string{`UPDATE charges SET status = 'expired' WHERE id = $1`}, false},
		{"declined with a date", []string{`UPDATE charges SET status = 'declined', settled_at = '2026-12-24T19:00:00Z' WHERE id = $1`}, true},
		{"expired with a date", []string{`UPDATE charges SET status = 'expired', settled_at = '2026-12-24T19:00:00Z' WHERE id = $1`}, true},
		{"pending with a date", []string{`UPDATE charges SET settled_at = '2026-12-24T19:00:00Z' WHERE id = $1`}, true},
		{"paid without a date", []string{`UPDATE charges SET status = 'paid', payer_account_id = 'a' WHERE id = $1`}, true},
		{"returned with another date", []string{pay, `UPDATE charges SET status = 'returned', settled_at = '2026-12-25T10:00:00Z' WHERE id = $1`}, true},
		{"returned without the date", []string{pay, `UPDATE charges SET status = 'returned', settled_at = NULL WHERE id = $1`}, true},
		{"another date after paid", []string{pay, `UPDATE charges SET settled_at = '2026-12-25T10:00:00Z' WHERE id = $1`}, true},
		{"another date after returned", []string{pay, giveBack, `UPDATE charges SET settled_at = '2026-12-25T10:00:00Z' WHERE id = $1`}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for i, step := range append([]string{pending}, tc.steps...) {
				_, err := db.ExecContext(t.Context(), step, tc.name)
				if want := tc.refused && i == len(tc.steps); (err != nil) != want {
					t.Fatalf("step %d: %v; want refused = %v", i, err, want)
				}
			}
		})
	}
}
