package coretest_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"flowbank/core/internal/coretest"
	"flowbank/core/internal/identity/credential"
	"flowbank/core/internal/ledger"
	"flowbank/core/internal/ledger/ledgertest"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/testkit"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func passwordMatches(t *testing.T, hash, password string) bool {
	t.Helper()
	slot, err := credential.AcquireSlot(t.Context())
	must(t, err)
	defer slot.Release()
	ok, err := slot.Verify(hash, password)
	must(t, err)
	return ok
}

// wantSecondFactor lê como o processo dono da conta e confere que o segredo que a pessoa tem é o que está gravado.
func wantSecondFactor(t *testing.T, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, p *coretest.Person, confirmed time.Time) {
	t.Helper()
	var sealed []byte
	var at time.Time
	must(t, q.QueryRow(t.Context(), "SELECT secret_ciphertext, confirmed_at FROM second_factors WHERE user_id = $1", p.ID).Scan(&sealed, &at))
	secret, err := credential.OpenTOTP(coretest.MFAKey, p.ID, sealed)
	must(t, err)
	if !bytes.Equal(secret, p.TOTPSecret) || len(secret) != 20 {
		t.Error("the person does not know the stored secret")
	}
	if off := at.Sub(confirmed).Abs(); off > time.Minute {
		t.Errorf("confirmed at %v, want %v", at, confirmed)
	}
	var known int
	if len(p.RecoveryCodes) != 10 {
		t.Fatalf("%d recovery codes, want 10", len(p.RecoveryCodes))
	}
	sum := sha256.Sum256([]byte(p.RecoveryCodes[9]))
	must(t, q.QueryRow(t.Context(), "SELECT count(*) FROM recovery_codes WHERE user_id = $1 AND code_hash = $2", p.ID, sum[:]).Scan(&known))
	if known != 1 {
		t.Error("the recovery code is not stored")
	}
}

func TestPeople(t *testing.T) {
	pg := testkit.Postgres(t, "core")
	api, admin := pg.Pool(t, db.Config{Role: "core_api"}), pg.Pool(t, db.Config{Role: "core_admin"})
	yesterday := time.Now().Add(-25 * time.Hour)
	ana, bia := coretest.Customer(t, pg), coretest.Customer(t, pg, coretest.WithSecondFactor(yesterday))
	caio := coretest.Admin(t, pg)

	var hash string
	var factors int
	must(t, api.QueryRow(t.Context(), "SELECT password_hash FROM users WHERE id = $1 AND email = $2 AND display_name = $3",
		ana.ID, ana.Email, ana.Name).Scan(&hash))
	if !passwordMatches(t, hash, ana.Password) || passwordMatches(t, hash, bia.Password) {
		t.Error("only the person's own password opens the account")
	}
	must(t, api.QueryRow(t.Context(), "SELECT count(*) FROM second_factors WHERE user_id = $1", ana.ID).Scan(&factors))
	if factors != 0 || ana.TOTPSecret != nil {
		t.Error("a second factor nobody asked for")
	}
	wantSecondFactor(t, api, bia, yesterday)

	var id uuid.UUID
	must(t, admin.QueryRow(t.Context(), "SELECT id, password_hash FROM admin_credentials($1)", caio.Email).Scan(&id, &hash))
	if id != caio.ID || !passwordMatches(t, hash, caio.Password) {
		t.Error("the administrator cannot sign in")
	}
	wantSecondFactor(t, admin, caio, time.Now().Add(-48*time.Hour))

	// Ninguém liga o segundo fator antes de existir, e o id leva a data da conta.
	var wrong int
	must(t, pg.Owner.QueryRow(t.Context(), `SELECT count(*) FROM users JOIN second_factors ON user_id = id
		WHERE created_at >= confirmed_at OR abs(extract(epoch FROM uuid_extract_timestamp(id) - created_at)) > 1`).Scan(&wrong))
	if wrong != 0 {
		t.Errorf("%d people older than their account", wrong)
	}
}

func TestFund(t *testing.T) {
	pg := testkit.Postgres(t, "core")
	api := pg.Pool(t, db.Config{Role: "core_api"})
	ana := coretest.Customer(t, pg)
	wallet, empty := coretest.Wallet(t, pg, ana.ID), coretest.Wallet(t, pg, ana.ID)
	coretest.Fund(t, pg, wallet, 1)
	coretest.Fund(t, pg, wallet, 2_500_000) // mais do que um depósito, e do que o teto de um dia, permitem
	for id, want := range map[uuid.UUID]int64{wallet: 2_500_001, empty: 0} {
		var got int64
		must(t, api.QueryRow(t.Context(), "SELECT balance_cents FROM accounts WHERE id = $1", id).Scan(&got))
		if got != want {
			t.Errorf("balance %d, want %d", got, want)
		}
	}
	// O teto de hoje continua inteiro para o teste.
	_, err := api.Exec(t.Context(), `INSERT INTO deposits (user_id, wallet_id, amount_cents, idempotency_key, request_hash, trace_id)
		VALUES ($1, $2, 1000000, $1, sha256(''), repeat('a', 32))`, ana.ID, wallet)
	if err != nil {
		t.Errorf("deposit of the whole daily cap: %v", err)
	}
	coretest.WantReconciled(t, pg)
}

func TestAt(t *testing.T) {
	pg := testkit.Postgres(t, "core")
	api := pg.Pool(t, db.Config{Role: "core_api"})
	ana, bia := coretest.Customer(t, pg), coretest.Customer(t, pg)
	from, to := coretest.Wallet(t, pg, ana.ID), coretest.Wallet(t, pg, bia.ID)
	// Pelo mesmo papel e caminho do produto: a hora é a única coisa que muda.
	transfer := func() (id uuid.UUID) {
		must(t, db.InTx(t.Context(), api, func(tx pgx.Tx) (err error) {
			id, err = ledgertest.Fake.Transfer(t.Context(), tx, ledger.TransferParams{InitiatedBy: ana.ID, SourceID: from,
				DestinationID: to, AmountCents: 10, IdempotencyKey: uuid.New(), TraceID: "0123456789abcdef0123456789abcdef"})
			return err
		}))
		return id
	}
	request := func(transaction uuid.UUID) error {
		_, err := api.Exec(t.Context(), `INSERT INTO reversal_requests (transaction_id, requested_by, reason, idempotency_key, request_hash, trace_id)
			VALUES ($1, $2, 'engano', $1, sha256(''), repeat('a', 32))`, transaction, ana.ID)
		return err
	}
	wantTime := func(id uuid.UUID, want time.Time) {
		t.Helper()
		var created, fromID, event time.Time
		var sameDay bool
		must(t, pg.Owner.QueryRow(t.Context(), `SELECT t.created_at, uuid_extract_timestamp(t.id), e.occurred_at,
			t.business_day = (t.created_at AT TIME ZONE 'America/Sao_Paulo')::date
			FROM transactions t JOIN outbox_events e ON e.data->>'id' = t.id::text WHERE t.id = $1`, id).Scan(&created, &fromID, &event, &sameDay))
		for name, got := range map[string]time.Time{"created_at": created, "id": fromID, "event": event} {
			if off := got.Sub(want).Abs(); off > 30*time.Second {
				t.Errorf("%s is %v, want %v", name, got, want)
			}
		}
		if !sameDay {
			t.Error("business_day is of another day")
		}
	}

	now := time.Now()
	old, recent := now.Add(-91*24*time.Hour), now.Add(-89*24*time.Hour)
	var first, second uuid.UUID
	coretest.At(t, pg, old, func() {
		coretest.Fund(t, pg, from, 1000)
		first = transfer()
	})
	coretest.At(t, pg, recent, func() { second = transfer() })
	third := transfer()
	wantTime(first, old)
	wantTime(second, recent)
	wantTime(third, now)
	if first.String() >= second.String() || second.String() >= third.String() {
		t.Error("the ids are not in order of time")
	}

	// É para isto que serve: prazos de verdade, conferidos pelo banco.
	var pgErr *pgconn.PgError
	if err := request(first); !errors.As(err, &pgErr) || pgErr.Code != "FB002" {
		t.Errorf("reversal after 91 days: %v, want FB002", err)
	}
	if err := request(second); err != nil {
		t.Errorf("reversal after 89 days: %v", err)
	}
	coretest.WantReconciled(t, pg)
}

// Um teste que para no meio de At não pode deixar o banco no passado para os seguintes.
func TestAtRestoresAfterFailure(t *testing.T) {
	pg := testkit.Postgres(t, "core")
	t.Run("stops in the middle", func(t *testing.T) {
		coretest.At(t, pg, time.Now().Add(-time.Hour), func() { t.SkipNow() })
	})
	var shifted int
	must(t, pg.Owner.QueryRow(t.Context(), "SELECT count(*) FROM pg_attrdef WHERE pg_get_expr(adbin, adrelid) LIKE '%interval%'").Scan(&shifted))
	if shifted != 0 {
		t.Errorf("%d columns are still in the past", shifted)
	}
}
