package coretest

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"flowbank/core/migrations"
	"flowbank/pkg/testkit"
)

const maxDeposit = 1_000_000 // o maior que o esquema aceita, e também o teto de um dia

// Wallet cria uma carteira vazia para o cliente.
func Wallet(t *testing.T, pg *testkit.PG, owner uuid.UUID) (id uuid.UUID) {
	t.Helper()
	err := pg.Owner.QueryRow(t.Context(), "INSERT INTO accounts (user_id, name) VALUES ($1, 'Carteira') RETURNING id", owner).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// Fund põe cents na carteira com depósitos creditados, tantos quantos forem precisos, e as contas continuam fechando.
// Cada um conta no teto de um dia remoto: o de hoje fica inteiro para o teste. Por isso o business_day deles é anterior a
// 2001, embora created_at seja de agora: uma soma por dia do limite, como a do painel, não os vê. Bloqueie a carteira depois, não antes.
func Fund(t *testing.T, pg *testkit.PG, wallet uuid.UUID, cents int64) {
	t.Helper()
	if cents <= 0 {
		t.Fatalf("Fund: %d centavos", cents)
	}
	err := pgx.BeginFunc(t.Context(), pg.Owner, func(tx pgx.Tx) error {
		// Um de cada vez por pessoa: dois ao mesmo tempo escolheriam o mesmo dia.
		if _, err := tx.Exec(t.Context(), "SELECT FROM users WHERE id = (SELECT user_id FROM accounts WHERE id = $1) FOR UPDATE", wallet); err != nil {
			return err
		}
		for ; cents > 0; cents -= maxDeposit {
			if err := deposit(t, tx, wallet, min(cents, maxDeposit)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Fund: %v", err)
	}
}

func deposit(t *testing.T, tx pgx.Tx, wallet uuid.UUID, cents int64) error {
	var request, transaction uuid.UUID
	err := tx.QueryRow(t.Context(), `
		INSERT INTO deposits (user_id, wallet_id, amount_cents, idempotency_key, request_hash, trace_id, business_day)
		SELECT user_id, id, $2, gen_random_uuid(), sha256(''), repeat('0', 32),
		       (SELECT least(min(business_day), '2001-01-01') - 1 FROM deposits d WHERE d.user_id = a.user_id)
		  FROM accounts a WHERE id = $1 RETURNING id`, wallet, cents).Scan(&request)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(t.Context(), "UPDATE deposits SET status = 'credited' WHERE id = $1", request); err != nil {
		return err
	}
	err = tx.QueryRow(t.Context(), `
		INSERT INTO transactions (type, status, source_account_id, destination_account_id, amount_cents, deposit_id,
		                          initiated_by, idempotency_key, request_hash, trace_id)
		SELECT 'deposit', 'completed', s.id, d.wallet_id, d.amount_cents, d.id, d.user_id, d.id, d.request_hash, d.trace_id
		  FROM deposits d, accounts s WHERE d.id = $1 AND s.kind = 'provider_settlement' RETURNING id`, request).Scan(&transaction)
	if err != nil {
		return err
	}
	_, err = tx.Exec(t.Context(), `
		INSERT INTO ledger_entries (transaction_id, account_id, amount_cents)
		SELECT id, source_account_id, -amount_cents FROM transactions WHERE id = $1
		UNION ALL SELECT id, destination_account_id, amount_cents FROM transactions WHERE id = $1`, transaction)
	return err
}

// At executa fn com o relógio dos registros em when, e o relógio anda enquanto fn roda. Toda linha que fn criar, por
// qualquer papel e pelo código do produto, nasce com id, datas e dia do limite daquele momento: core_owner muda o
// valor padrão das colunas e o devolve no fim. Só os valores padrão mudam. O resto do banco segue na hora real:
//
//   - os prazos são conferidos contra ela: aprovar aqui um estorno pedido há mais de 7 dias dá FB003;
//   - lock_daily_transfers mostra o uso de hoje, embora a transferência some no dia de when;
//   - o que um UPDATE grava, como updated_at e decided_at, leva a hora real.
//
// Vale para o banco inteiro: não use com outro teste gravando nele nem com uma transação aberta. O extrato segue a
// ordem de gravação, então grave o passado antes do presente, do mais antigo para o mais novo.
func At(t *testing.T, pg *testkit.PG, when time.Time, fn func()) {
	t.Helper()
	rows, err := pg.Owner.Query(t.Context(), `
		SELECT format('ALTER TABLE %s ALTER COLUMN %I SET DEFAULT ', adrelid::regclass, attname), pg_get_expr(adbin, adrelid),
		       ($1 - clock_timestamp())::text
		  FROM pg_attrdef JOIN pg_attribute ON attrelid = adrelid AND attnum = adnum JOIN pg_class c ON c.oid = adrelid
		 WHERE c.relnamespace = 'public'::regnamespace AND pg_get_expr(adbin, adrelid) ~ '(now|clock_timestamp|uuidv7)\('`, when)
	if err != nil {
		t.Fatal(err)
	}
	var past, present []string
	var change, original, shift string
	_, err = pgx.ForEachRow(rows, []any{&change, &original, &shift}, func() error {
		if strings.Contains(original, "interval") {
			return fmt.Errorf("já há um At em andamento: %s", original)
		}
		shift := "interval '" + shift + "'"
		present = append(present, change+original)
		past = append(past, change+strings.NewReplacer("uuidv7()", "uuidv7("+shift+")", "now()", "(now() + "+shift+")",
			"clock_timestamp()", "(clock_timestamp() + "+shift+")").Replace(original))
		return nil
	})
	if err != nil {
		t.Fatalf("At: %v", err)
	}
	set := func(statements []string, onFailure string) {
		// Com uma transação aberta em alguma tabela, é melhor dizer do que esperar para sempre.
		sql := "SET LOCAL lock_timeout = '5s'; " + strings.Join(statements, "; ")
		if _, err := pg.Owner.Exec(t.Context(), sql); err != nil {
			t.Fatalf("At: %s: %v", onFailure, err)
		}
	}
	set(past, "o relógio não mudou")
	defer set(present, "O BANCO CONTINUA NO PASSADO, e os próximos testes com ele não valem")
	fn()
}

// WantReconciled falha se a reconciliação do core, a mesma do core-worker, achar alguma divergência.
func WantReconciled(t *testing.T, pg *testkit.PG) {
	t.Helper()
	query, err := migrations.FS.ReadFile("reconciliation.sql")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := pg.Owner.Query(t.Context(), string(query))
	if err != nil {
		t.Fatal(err)
	}
	findings, err := pgx.CollectRows(rows, pgx.RowToMap)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range findings {
		t.Errorf("reconciliação: %v", f)
	}
}
