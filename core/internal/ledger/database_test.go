package ledger_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"flowbank/core/internal/coretest"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/testkit"
)

var settlement = uuid.MustParse("00000000-0000-0000-0000-000000000001")

type entry struct {
	account uuid.UUID
	cents   int64
}

// movement é o que um processo invadido, ou com defeito, poderia gravar sem passar pelo pacote ledger.
type movement struct {
	kind, status        string
	code                *string
	source, destination uuid.UUID
	cents               int64
	deposit, reverses   *uuid.UUID
	by, key             uuid.UUID
	entries             []entry
}

// balanced preenche os dois lançamentos certos para o valor e as contas de m.
func (m movement) balanced() movement {
	m.entries = []entry{{m.source, -m.cents}, {m.destination, m.cents}}
	return m
}

// database é um PostgreSQL com os papéis de verdade, usado sem o pacote ledger: o que o banco recusa sozinho.
type database struct {
	pg    *testkit.PG
	pools map[string]*pgxpool.Pool
}

// commit grava first, se houver, e m, e devolve o erro do COMMIT. Os comandos antes dele têm de passar.
func (d database) commit(t *testing.T, role, first string, id uuid.UUID, m *movement) error {
	t.Helper()
	tx, err := d.pools[role].Begin(t.Context())
	must(t, err)
	defer func() { _ = tx.Rollback(t.Context()) }()
	if first != "" {
		_, err := tx.Exec(t.Context(), first, id)
		must(t, err)
	}
	if m != nil {
		var transaction uuid.UUID
		must(t, tx.QueryRow(t.Context(), `INSERT INTO transactions (type, status, rejection_code, source_account_id, destination_account_id,
			amount_cents, deposit_id, reverses_transaction_id, initiated_by, idempotency_key, request_hash, trace_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, sha256(''), repeat('a', 32)) RETURNING id`,
			m.kind, m.status, m.code, m.source, m.destination, m.cents, m.deposit, m.reverses, m.by, m.key).Scan(&transaction))
		for _, e := range m.entries {
			must(t, addEntry(t, tx, transaction, e))
		}
	}
	return tx.Commit(t.Context())
}

func addEntry(t *testing.T, tx pgx.Tx, transaction uuid.UUID, e entry) error {
	t.Helper()
	_, err := tx.Exec(t.Context(), "INSERT INTO ledger_entries (transaction_id, account_id, amount_cents) VALUES ($1, $2, $3)", transaction, e.account, e.cents)
	return err
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// refused confere também o motivo: outra conferência poderia recusar o mesmo caso e esconder a falta desta.
func refused(t *testing.T, err error, reason string) {
	t.Helper()
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "23000" || !strings.Contains(pg.Message, reason) {
		t.Errorf("COMMIT: got %v, want a refusal because it %q", err, reason)
	}
}

// Regras 2, 7, 9, 12 e 13 de docs/architecture/regras-financeiras.md, tentadas direto no banco.
func TestDatabaseRefuses(t *testing.T) {
	pg := testkit.Postgres(t, "core")
	d := database{pg, map[string]*pgxpool.Pool{}}
	for _, role := range []string{"core_api", "core_admin", "core_worker"} {
		d.pools[role] = pg.Pool(t, db.Config{Role: role})
	}
	ana, bia := coretest.Customer(t, pg), coretest.Customer(t, pg)
	a, b := coretest.Wallet(t, pg, ana.ID), coretest.Wallet(t, pg, bia.ID)
	otherA, otherB, frozen := coretest.Wallet(t, pg, ana.ID), coretest.Wallet(t, pg, bia.ID), coretest.Wallet(t, pg, ana.ID)
	for _, wallet := range []uuid.UUID{a, b, otherB, frozen} {
		coretest.Fund(t, pg, wallet, 500_000)
	}
	_, err := pg.Owner.Exec(t.Context(), "UPDATE accounts SET frozen_at = now() WHERE id = $1", frozen)
	must(t, err)

	transfer := func(cents int64) movement {
		return movement{kind: "transfer", status: "completed", source: a, destination: b, cents: cents, by: ana.ID, key: uuid.New()}.balanced()
	}
	const unbalanced, wrongKind = "is not balanced", "uses the wrong kind of account"

	t.Run("transfer", func(t *testing.T) {
		for name, tc := range map[string]struct {
			reason string
			change func(*movement)
		}{
			"no entries":             {unbalanced, func(m *movement) { m.entries = nil }},
			"only the debit":         {unbalanced, func(m *movement) { m.entries = m.entries[:1] }},
			"only the credit":        {unbalanced, func(m *movement) { m.entries = m.entries[1:] }},
			"credit above the debit": {unbalanced, func(m *movement) { m.entries[1].cents++ }},
			"debit below the amount": {unbalanced, func(m *movement) { m.entries[0].cents++ }},
			"both above the amount":  {unbalanced, func(m *movement) { m.entries[0].cents--; m.entries[1].cents++ }},
			"sides exchanged":        {unbalanced, func(m *movement) { m.entries[0].cents, m.entries[1].cents = 100, -100 }},
			"credit in other wallet": {unbalanced, func(m *movement) { m.entries[1].account = otherB }},
			"third entry":            {unbalanced, func(m *movement) { m.entries = append(m.entries, entry{otherA, 1}) }},
			"rejected with entries":  {"has entries", func(m *movement) { m.status, m.code = "rejected", new("insufficient_funds") }},
			"in the name of another": {"was not initiated by the payer", func(m *movement) { m.by = bia.ID }},
			"rejected, of another": {"was not initiated by the payer", func(m *movement) {
				m.status, m.code, m.by, m.entries = "rejected", new("insufficient_funds"), bia.ID, nil
			}},
			"from a frozen wallet":    {"leaves a frozen wallet", func(m *movement) { m.source = frozen; *m = m.balanced() }},
			"from the provider":       {wrongKind, func(m *movement) { m.source = settlement; *m = m.balanced() }}, // criaria dinheiro
			"to the provider account": {wrongKind, func(m *movement) { m.destination = settlement; *m = m.balanced() }},
		} {
			t.Run(name, func(t *testing.T) {
				m := transfer(100)
				tc.change(&m)
				refused(t, d.commit(t, "core_api", "", uuid.Nil, &m), tc.reason)
			})
		}
		m := transfer(100)
		must(t, d.commit(t, "core_api", "", uuid.Nil, &m)) // sem nenhuma dessas mudanças, passa

		t.Run("entry added later", func(t *testing.T) {
			var id uuid.UUID
			must(t, pg.Owner.QueryRow(t.Context(), "SELECT id FROM transactions WHERE idempotency_key = $1", m.key).Scan(&id))
			tx, err := d.pools["core_api"].Begin(t.Context())
			must(t, err)
			must(t, addEntry(t, tx, id, entry{otherA, 1}))
			refused(t, tx.Commit(t.Context()), unbalanced)
		})
	})

	t.Run("trace_id", func(t *testing.T) {
		for table, insert := range map[string]string{
			"transactions": `INSERT INTO transactions (type, status, rejection_code, source_account_id, destination_account_id, amount_cents, initiated_by, idempotency_key, request_hash, trace_id)
				VALUES ('transfer', 'rejected', 'insufficient_funds', $1, $2, 100, $3, uuidv7(), sha256(''), $4)`,
			"deposits": `INSERT INTO deposits (wallet_id, user_id, amount_cents, idempotency_key, request_hash, trace_id)
				SELECT $1, $3, 100, uuidv7(), sha256(''), $4 WHERE $2::uuid IS NOT NULL`,
		} {
			for code, trace := range map[string]*string{"23502": nil, "23514": new("")} {
				_, err := d.pools["core_api"].Exec(t.Context(), insert, a, b, ana.ID, trace)
				var pg *pgconn.PgError
				if !errors.As(err, &pg) || pg.Code != code || pg.TableName != table || code == "23502" && pg.ColumnName != "trace_id" {
					t.Errorf("%s: got %v, want SQLSTATE %s for trace_id", table, err, code)
				}
			}
		}
	})

	t.Run("deposit", func(t *testing.T) {
		const credited, mismatch = "UPDATE deposits SET status = 'credited' WHERE id = $1", "does not match its request"
		var id uuid.UUID
		must(t, d.pools["core_api"].QueryRow(t.Context(), `INSERT INTO deposits (user_id, wallet_id, amount_cents, idempotency_key, request_hash, trace_id)
			VALUES ($1, $2, 1500, uuidv7(), sha256(''), repeat('a', 32)) RETURNING id`, ana.ID, a).Scan(&id))
		credit := func() movement {
			return movement{kind: "deposit", status: "completed", source: settlement, destination: a, cents: 1500, deposit: &id, by: ana.ID, key: id}.balanced()
		}
		for name, tc := range map[string]struct {
			first, reason string
			change        func(*movement)
		}{
			"other amount":         {credited, mismatch, func(m *movement) { m.cents = 1501; *m = m.balanced() }},
			"other wallet":         {credited, mismatch, func(m *movement) { m.destination = otherA; *m = m.balanced() }},
			"wallet of another":    {credited, mismatch, func(m *movement) { m.destination = b; *m = m.balanced() }},
			"in another's name":    {credited, mismatch, func(m *movement) { m.by = bia.ID }},
			"other key":            {credited, mismatch, func(m *movement) { m.key = uuid.New() }},
			"request not credited": {"", mismatch, func(*movement) {}},
			"out of a wallet":      {credited, wrongKind, func(m *movement) { m.source = b; *m = m.balanced() }},
		} {
			t.Run(name, func(t *testing.T) {
				m := credit()
				tc.change(&m)
				refused(t, d.commit(t, "core_worker", tc.first, id, &m), tc.reason)
			})
		}
		m := credit()
		must(t, d.commit(t, "core_worker", credited, id, &m))
	})

	t.Run("reversal", func(t *testing.T) {
		const approved = "UPDATE reversal_requests SET status = 'approved' WHERE id = $1"
		const mirror, approval = "does not mirror a completed transfer", "was not approved"
		admins := []uuid.UUID{coretest.Admin(t, pg).ID, coretest.Admin(t, pg).ID}
		removed := coretest.Admin(t, pg).ID
		// original faz uma transferência, pede o estorno e o aprova. Devolve o estorno certo dela.
		original := func(t *testing.T, cents int64, by ...uuid.UUID) (request uuid.UUID, m movement) {
			t.Helper()
			o := transfer(cents)
			must(t, d.commit(t, "core_api", "", uuid.Nil, &o))
			var id uuid.UUID
			must(t, pg.Owner.QueryRow(t.Context(), "SELECT id FROM transactions WHERE idempotency_key = $1", o.key).Scan(&id))
			must(t, d.pools["core_api"].QueryRow(t.Context(), `INSERT INTO reversal_requests (transaction_id, requested_by, reason, idempotency_key, request_hash, trace_id)
				VALUES ($1, $2, 'engano', uuidv7(), sha256(''), repeat('a', 32)) RETURNING id`, id, ana.ID).Scan(&request))
			for _, admin := range by {
				_, err := d.pools["core_admin"].Exec(t.Context(), "INSERT INTO reversal_approvals (request_id, admin_id) VALUES ($1, $2)", request, admin)
				must(t, err)
			}
			return request, movement{kind: "reversal", status: "completed", source: b, destination: a, cents: cents, reverses: &id, by: ana.ID, key: request}.balanced()
		}
		request, right := original(t, 100, admins[0])
		for name, tc := range map[string]struct {
			first, reason string
			change        func(*movement)
		}{
			"other amount":      {approved, mirror, func(m *movement) { m.cents = 99; *m = m.balanced() }},
			"other source":      {approved, mirror, func(m *movement) { m.source = otherB; *m = m.balanced() }},
			"other destination": {approved, mirror, func(m *movement) { m.destination = otherA; *m = m.balanced() }},
			"in another's name": {approved, approval, func(m *movement) { m.by = bia.ID }},
			"request pending":   {"", approval, func(*movement) {}},
		} {
			t.Run(name, func(t *testing.T) {
				m := right
				tc.change(&m)
				refused(t, d.commit(t, "core_admin", tc.first, request, &m), tc.reason)
			})
		}
		t.Run("approved without moving money", func(t *testing.T) {
			refused(t, d.commit(t, "core_admin", approved, request, nil), "was approved without a reversal")
		})
		t.Run("request of another transfer", func(t *testing.T) {
			_, other := original(t, 100, admins[0])
			other.key = request
			// check_transaction também o confere, mas nunca chega a ser a única: approval_moves_money exige o estorno da
			// transferência do pedido, e idempotency não deixa um segundo com a mesma chave.
			refused(t, d.commit(t, "core_admin", approved, request, &other), "was approved without a reversal")
		})
		must(t, d.commit(t, "core_admin", approved, request, &right))

		t.Run("of a reversal", func(t *testing.T) {
			var id uuid.UUID
			must(t, pg.Owner.QueryRow(t.Context(), "SELECT id FROM transactions WHERE idempotency_key = $1", request).Scan(&id))
			again := movement{kind: "reversal", status: "completed", source: a, destination: b, cents: 100, reverses: &id, by: ana.ID, key: uuid.New()}.balanced()
			refused(t, d.commit(t, "core_admin", "", uuid.Nil, &again), mirror)
		})
		t.Run("of a rejected transfer", func(t *testing.T) {
			o := transfer(100)
			o.status, o.code, o.entries = "rejected", new("insufficient_funds"), nil
			must(t, d.commit(t, "core_api", "", uuid.Nil, &o))
			var id uuid.UUID
			must(t, pg.Owner.QueryRow(t.Context(), "SELECT id FROM transactions WHERE idempotency_key = $1", o.key).Scan(&id))
			m := movement{kind: "reversal", status: "completed", source: b, destination: a, cents: 100, reverses: &id, by: ana.ID, key: uuid.New()}.balanced()
			refused(t, d.commit(t, "core_admin", "", uuid.Nil, &m), mirror)
		})
		t.Run("without approval", func(t *testing.T) {
			request, m := original(t, 100)
			refused(t, d.commit(t, "core_admin", approved, request, &m), approval)
		})
		t.Run("one approval above R$ 1.000,00", func(t *testing.T) {
			request, m := original(t, 100_001, admins[0])
			refused(t, d.commit(t, "core_admin", approved, request, &m), approval)
		})
		t.Run("approved by who was removed", func(t *testing.T) {
			request, m := original(t, 100_001, admins[0], removed)
			_, err := pg.Owner.Exec(t.Context(), "SELECT remove_admin($1)", removed)
			must(t, err)
			refused(t, d.commit(t, "core_admin", approved, request, &m), approval)
			_, err = d.pools["core_admin"].Exec(t.Context(), "INSERT INTO reversal_approvals (request_id, admin_id) VALUES ($1, $2)", request, admins[1])
			must(t, err)
			must(t, d.commit(t, "core_admin", approved, request, &m)) // com as duas de quem continua, passa
		})
	})

	coretest.WantReconciled(t, pg)
}
