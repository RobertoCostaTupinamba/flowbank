// Package ledgertest diz, em testes, o que o ledger tem de fazer, e traz uma versão simples dele para quem ainda não
// tem a verdadeira.
package ledgertest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"flowbank/core/internal/coretest"
	"flowbank/core/internal/ledger"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/testkit"
)

// Ledger reúne as quatro funções, com as assinaturas congeladas do pacote ledger.
type Ledger struct {
	Lock          func(ctx context.Context, tx pgx.Tx, ids ...uuid.UUID) ([]ledger.Account, error)
	Transfer      func(ctx context.Context, tx pgx.Tx, p ledger.TransferParams) (transactionID uuid.UUID, err error)
	CreditDeposit func(ctx context.Context, tx pgx.Tx, depositID uuid.UUID, traceID string) (transactionID uuid.UUID, err error)
	Reverse       func(ctx context.Context, tx pgx.Tx, reversalRequestID uuid.UUID, traceID string) (transactionID uuid.UUID, err error)
}

// Contract confere l contra um PostgreSQL próprio, com os papéis de produção. Não pode rodar em teste paralelo.
func Contract(t *testing.T, l Ledger) {
	pg := testkit.Postgres(t, "core")
	c := &contract{Ledger: l, pg: pg, pools: map[string]*pgxpool.Pool{}}
	for _, role := range []string{api, worker, admin} {
		c.pools[role] = pg.Pool(t, db.Config{Role: role, MaxConns: crossedConns})
	}
	c.ana, c.bia = coretest.Customer(t, pg), coretest.Customer(t, pg)
	c.admins = [2]*coretest.Person{coretest.Admin(t, pg), coretest.Admin(t, pg)}

	t.Run("transfer moves exact balances", c.transferMoves)
	t.Run("rejected transfer moves nothing", c.rejectedMovesNothing)
	t.Run("crossed transfers", c.crossedTransfers)
	t.Run("overdraft is refused by the database", c.overdraft)
	t.Run("the same key moves money once", c.sameKey)
	t.Run("daily limit is refused by the database", c.dailyLimit)
	t.Run("deposit is credited once", c.depositOnce)
	t.Run("reversal mirrors the original", c.reversalMirrors)
	t.Run("reversal without balance", c.reversalWithoutBalance)
	t.Run("unknown request", c.unknownRequest)
	t.Run("wrong role", c.wrongRole)
	t.Run("lock returns what was asked", c.lockReturns)
	t.Run("database errors arrive whole", c.errorsArriveWhole)
	t.Run("lock waits and reads current values", c.lockIsCurrent)
	t.Run("accounts are locked in id order", c.lockOrder)
	t.Run("deposit holds the provider account", c.depositHoldsProvider)
	t.Run("reconciliation", func(t *testing.T) { coretest.WantReconciled(t, pg) })
}

const (
	api, worker, admin = "core_api", "core_worker", "core_admin"
	traceID            = "0123456789abcdef0123456789abcdef"

	crossedConns = 20
	crossedTotal = 1000
)

var settlement = uuid.MustParse("00000000-0000-0000-0000-000000000001")

type contract struct {
	Ledger
	pg    *testkit.PG
	pools map[string]*pgxpool.Pool

	ana, bia *coretest.Person // as mesmas em todos os casos; as carteiras, não
	admins   [2]*coretest.Person
}

// in executa fn como os processos fazem: no papel dado, com db.InTx.
func (c *contract) in(t *testing.T, role string, fn func(tx pgx.Tx) error) error {
	t.Helper()
	err := db.InTx(t.Context(), c.pools[role], fn)
	skipIfMissing(t, err)
	return err
}

func skipIfMissing(t *testing.T, err error) {
	t.Helper()
	if errors.Is(err, ledger.ErrNotImplemented) {
		t.Skip("falta implementar o pacote ledger: ", err)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (c *contract) wallet(t *testing.T, owner *coretest.Person, cents int64) uuid.UUID {
	t.Helper()
	id := coretest.Wallet(t, c.pg, owner.ID)
	if cents > 0 {
		coretest.Fund(t, c.pg, id, cents)
	}
	return id
}

func (c *contract) freeze(t *testing.T, wallets ...uuid.UUID) {
	t.Helper()
	_, err := c.pg.Owner.Exec(t.Context(), "UPDATE accounts SET frozen_at = clock_timestamp() WHERE id = ANY($1)", wallets)
	must(t, err)
}

func (c *contract) wantBalance(t *testing.T, account uuid.UUID, want int64) {
	t.Helper()
	var got int64
	must(t, c.pg.Owner.QueryRow(t.Context(), "SELECT balance_cents FROM accounts WHERE id = $1", account).Scan(&got))
	if got != want {
		t.Errorf("balance of %s is %d, want %d", account, got, want)
	}
}

// record é a transação como ficou no banco, sem id, datas nem resumo do pedido.
type record struct {
	Type, Status        string
	RejectionCode       pgtype.Text
	Source, Destination uuid.UUID
	AmountCents         int64
	Description         pgtype.Text
	DepositID, Reverses uuid.NullUUID
	InitiatedBy, Key    uuid.UUID
	TraceID             string
}

func (c *contract) wantRecord(t *testing.T, id uuid.UUID, want record) {
	t.Helper()
	rows, err := c.pg.Owner.Query(t.Context(), `SELECT type, status, rejection_code, source_account_id, destination_account_id,
		amount_cents, description, deposit_id, reverses_transaction_id, initiated_by, idempotency_key, trace_id
		FROM transactions WHERE id = $1`, id)
	must(t, err)
	got, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[record])
	if err != nil {
		t.Fatalf("transaction %s: %v", id, err)
	}
	if got != want {
		t.Errorf("transaction\n got %+v\nwant %+v", got, want)
	}

	entries, wantEntries := map[uuid.UUID]int64{}, map[uuid.UUID]int64{}
	rows, err = c.pg.Owner.Query(t.Context(), "SELECT account_id, amount_cents FROM ledger_entries WHERE transaction_id = $1", id)
	must(t, err)
	var account uuid.UUID
	var cents int64
	_, err = pgx.ForEachRow(rows, []any{&account, &cents}, func() error { entries[account] = cents; return nil })
	must(t, err)
	if want.Status == "completed" {
		wantEntries[want.Source], wantEntries[want.Destination] = -want.AmountCents, want.AmountCents
	}
	if !maps.Equal(entries, wantEntries) {
		t.Errorf("entries %v, want %v", entries, wantEntries)
	}
}

func params(from *coretest.Person, source, destination uuid.UUID, cents int64) ledger.TransferParams {
	return ledger.TransferParams{InitiatedBy: from.ID, SourceID: source, DestinationID: destination, AmountCents: cents,
		IdempotencyKey: uuid.New(), RequestHash: [32]byte{1, 2, 3}, TraceID: traceID}
}

// transfer trava as contas e grava, como payments fará.
func (c *contract) transfer(t *testing.T, role string, p ledger.TransferParams) (id uuid.UUID, err error) {
	t.Helper()
	err = db.InTx(t.Context(), c.pools[role], func(tx pgx.Tx) error {
		if _, err := c.Lock(t.Context(), tx, p.SourceID, p.DestinationID); err != nil {
			return err
		}
		id, err = c.Transfer(t.Context(), tx, p)
		return err
	})
	return id, err
}

func (c *contract) mustTransfer(t *testing.T, p ledger.TransferParams) (id uuid.UUID) {
	t.Helper()
	id, err := c.transfer(t, api, p)
	skipIfMissing(t, err)
	must(t, err)
	return id
}

func transferRecord(p ledger.TransferParams) record {
	r := record{Type: "transfer", Status: "completed", Source: p.SourceID, Destination: p.DestinationID,
		AmountCents: p.AmountCents, InitiatedBy: p.InitiatedBy, Key: p.IdempotencyKey, TraceID: p.TraceID}
	if p.Description != nil {
		r.Description = pgtype.Text{String: *p.Description, Valid: true}
	}
	if p.RejectionCode != "" {
		r.Status, r.RejectionCode = "rejected", pgtype.Text{String: p.RejectionCode, Valid: true}
	}
	return r
}

func (c *contract) wantHash(t *testing.T, id uuid.UUID, want [32]byte) {
	t.Helper()
	var got []byte
	must(t, c.pg.Owner.QueryRow(t.Context(), "SELECT request_hash FROM transactions WHERE id = $1", id).Scan(&got))
	if !bytes.Equal(got, want[:]) {
		t.Errorf("request_hash %x, want %x", got, want)
	}
}

func (c *contract) transferMoves(t *testing.T) {
	ana, bia := c.ana, c.bia
	source, other := c.wallet(t, ana, 10_000), c.wallet(t, ana, 700)
	destination, frozen := c.wallet(t, bia, 500), c.wallet(t, bia, 0)
	c.freeze(t, frozen)
	for _, tc := range []struct {
		name                            string
		destination                     uuid.UUID
		cents                           int64
		description                     *string
		wantSource, wantOther, wantDest int64
	}{
		{"to someone else", destination, 1234, new("almoço"), 8766, 700, 1734},
		{"without description", destination, 1, nil, 8765, 700, 1735},
		{"between own wallets", other, 65, nil, 8700, 765, 1735},
		{"to a frozen wallet", frozen, 8700, nil, 0, 765, 1735}, // e até o último centavo
	} {
		p := params(ana, source, tc.destination, tc.cents)
		p.Description = tc.description
		id := c.mustTransfer(t, p)
		c.wantRecord(t, id, transferRecord(p))
		c.wantHash(t, id, p.RequestHash)
		c.wantBalance(t, source, tc.wantSource)
		c.wantBalance(t, other, tc.wantOther)
		c.wantBalance(t, destination, tc.wantDest)
		if t.Failed() {
			t.Fatalf("in %q", tc.name)
		}
	}
	c.wantBalance(t, frozen, 8700)
}

func (c *contract) rejectedMovesNothing(t *testing.T) {
	ana, bia := c.ana, c.bia
	source, destination := c.wallet(t, ana, 1000), c.wallet(t, bia, 50)
	for _, code := range []string{"insufficient_funds", "daily_limit_exceeded", "wallet_frozen"} {
		if code == "wallet_frozen" {
			c.freeze(t, source)
		}
		p := params(ana, source, destination, 900) // caberia no saldo: só o código impede
		p.RejectionCode, p.Description = code, new("almoço")
		id := c.mustTransfer(t, p)
		c.wantRecord(t, id, transferRecord(p))
		c.wantHash(t, id, p.RequestHash) // a rejeição consome a chave: repetir o pedido compara este resumo
		c.wantBalance(t, source, 1000)
		c.wantBalance(t, destination, 50)
	}
}

// Aqui a fila é o próprio caso: cada transferência espera por até 19 outras nas mesmas contas, e em uma máquina cheia isso
// passa dos 3 s de um comando e dos 8 s de db.InTx sem defeito nenhum. Por isso as transações correm sem db.InTx e sem os
// prazos do banco, que têm teste próprio em pkg/platform/db. O deadlock não depende deles: o PostgreSQL o acha sozinho e,
// sem nova tentativa, ele chega aqui como erro. O contador acusa o que o próprio ledger escondesse.
func (c *contract) crossedTransfers(t *testing.T) {
	ana, bia := c.ana, c.bia
	a, b := c.wallet(t, ana, 10_000), c.wallet(t, bia, 10_000)
	c.mustTransfer(t, params(ana, a, b, 1)) // pula aqui, e não nas goroutines, se faltar implementar
	before := c.deadlocks(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute) // só para não ficar preso: sem ele, valeria o do go test
	defer cancel()

	var senders sync.WaitGroup
	for range crossedConns {
		senders.Go(func() {
			for i := range crossedTotal / crossedConns {
				p := params(ana, a, b, 3)
				if i%2 == 1 {
					p = params(bia, b, a, 2)
				}
				if err := pgx.BeginFunc(ctx, c.pools[api], func(tx pgx.Tx) error {
					if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = 0; SET LOCAL idle_in_transaction_session_timeout = 0"); err != nil {
						return err
					}
					if _, err := c.Lock(ctx, tx, p.SourceID, p.DestinationID); err != nil {
						return err
					}
					_, err := c.Transfer(ctx, tx, p)
					return err
				}); err != nil {
					t.Errorf("transfer: %v", err)
					return
				}
			}
		})
	}
	senders.Wait()

	c.wantBalance(t, a, 10_000-1-500*3+500*2)
	c.wantBalance(t, b, 10_000+1+500*3-500*2)
	if after := c.deadlocks(t); after != before {
		t.Errorf("%d deadlocks", after-before)
	}
}

// deadlocks lê o contador do banco depois de encerrar as conexões do core_api: cada uma só entrega o que contou de
// tempos em tempos ou quando termina.
func (c *contract) deadlocks(t *testing.T) (n int64) {
	t.Helper()
	c.pools[api].Reset()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var open int
		must(t, c.pg.Owner.QueryRow(t.Context(), "SELECT count(*) FROM pg_stat_activity WHERE usename = $1", api).Scan(&open))
		if open == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d connections of %s are still open", open, api)
		}
	}
	must(t, c.pg.Owner.QueryRow(t.Context(),
		"SELECT deadlocks FROM pg_stat_database WHERE datname = current_database()").Scan(&n))
	return n
}

func wantConstraint(t *testing.T, err error, constraint string) {
	t.Helper()
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.ConstraintName != constraint {
		t.Errorf("got %v, want a violation of %s", err, constraint)
	}
}

func (c *contract) overdraft(t *testing.T) {
	ana, bia := c.ana, c.bia
	source, destination := c.wallet(t, ana, 1000), c.wallet(t, bia, 0)
	p := params(ana, source, destination, 1001)
	_, err := c.transfer(t, api, p)
	skipIfMissing(t, err)
	wantConstraint(t, err, "wallet_not_negative")
	c.wantBalance(t, source, 1000)
	c.wantBalance(t, destination, 0)
	c.wantRecorded(t, p.IdempotencyKey, 0)
}

func (c *contract) wantRecorded(t *testing.T, key uuid.UUID, want int) {
	t.Helper()
	var got int
	must(t, c.pg.Owner.QueryRow(t.Context(), "SELECT count(*) FROM transactions WHERE idempotency_key = $1", key).Scan(&got))
	if got != want {
		t.Errorf("%d transactions with the key, want %d", got, want)
	}
}

// Achar a repetição e devolver a resposta antiga é de quem chama. Aqui ela não pode passar por uma transferência nova.
func (c *contract) sameKey(t *testing.T) {
	source, destination := c.wallet(t, c.ana, 1000), c.wallet(t, c.bia, 0)
	p := params(c.ana, source, destination, 100)
	c.mustTransfer(t, p)
	other := p
	other.AmountCents = 200
	for _, again := range []ledger.TransferParams{p, other} {
		_, err := c.transfer(t, api, again)
		wantConstraint(t, err, "idempotency")
	}
	c.wantRecorded(t, p.IdempotencyKey, 1)
	c.wantBalance(t, source, 900)
	c.wantBalance(t, destination, 100)
}

func wantCode(t *testing.T, what string, err error, code string) {
	t.Helper()
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != code {
		t.Errorf("%s: got %v, want SQLSTATE %s", what, err, code)
	}
}

// O limite pode baixar entre a decisão de quem chama e a gravação. Pelo código, db.InTx tenta de novo.
func (c *contract) dailyLimit(t *testing.T) {
	caio := coretest.Customer(t, c.pg)
	_, err := c.pg.Owner.Exec(t.Context(), "UPDATE users SET daily_limit_cents = 500 WHERE id = $1", caio.ID)
	must(t, err)
	source, destination := c.wallet(t, caio, 1000), c.wallet(t, c.bia, 0)
	p := params(caio, source, destination, 501)
	_, err = c.transfer(t, api, p)
	skipIfMissing(t, err)
	wantCode(t, "Transfer", err, "FB001")
	c.wantRecorded(t, p.IdempotencyKey, 0)
	c.wantBalance(t, source, 1000)
	c.wantBalance(t, destination, 0)
}

func (c *contract) requestDeposit(t *testing.T, owner *coretest.Person, wallet uuid.UUID, cents int64) (id uuid.UUID) {
	t.Helper()
	must(t, c.pools[api].QueryRow(t.Context(), `INSERT INTO deposits (user_id, wallet_id, amount_cents, idempotency_key, request_hash, trace_id)
		VALUES ($1, $2, $3, $4, sha256(''), repeat('f', 32)) RETURNING id`, owner.ID, wallet, cents, uuid.New()).Scan(&id))
	return id
}

// settle trava o pedido, muda a situação e chama move, nas duas ordens possíveis.
func (c *contract) settle(t *testing.T, role, table, status string, request uuid.UUID, statusFirst bool,
	move func(context.Context, pgx.Tx, uuid.UUID, string) (uuid.UUID, error)) (id uuid.UUID, err error) {
	t.Helper()
	ctx := t.Context()
	err = c.in(t, role, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT FROM "+table+" WHERE id = $1 FOR UPDATE", request); err != nil {
			return err
		}
		change := func() error {
			_, err := tx.Exec(ctx, "UPDATE "+table+" SET status = $2 WHERE id = $1", request, status)
			return err
		}
		if statusFirst {
			if err := change(); err != nil {
				return err
			}
		}
		if id, err = move(ctx, tx, request, traceID); err != nil || statusFirst {
			return err
		}
		return change()
	})
	return id, err
}

func (c *contract) depositOnce(t *testing.T) {
	ana := c.ana
	for _, tc := range []struct {
		from                string
		statusFirst, frozen bool
	}{
		{"requested", true, false}, // o aviso chegou antes de o core guardar a cobrança
		{"requested", false, false},
		{"awaiting_payment", true, false},
		{"awaiting_payment", false, false},
		{"expired", true, false}, // "pago" depois de "vencido" ou "recusado" credita: o dinheiro já saiu da origem
		{"expired", false, false},
		{"declined", true, false},
		{"declined", false, false},
		{"awaiting_payment", true, true}, // e o bloqueio não o impede de entrar
	} {
		wallet := c.wallet(t, ana, 40)
		request := c.requestDeposit(t, ana, wallet, 2500)
		_, err := c.pools[worker].Exec(t.Context(), "UPDATE deposits SET status = $2 WHERE id = $1", request, tc.from)
		must(t, err)
		if tc.frozen {
			c.freeze(t, wallet)
		}
		id, err := c.settle(t, worker, "deposits", "credited", request, tc.statusFirst, c.CreditDeposit)
		if err != nil {
			t.Fatalf("%+v: %v", tc, err)
		}
		c.wantRecord(t, id, record{Type: "deposit", Status: "completed", Source: settlement, Destination: wallet, AmountCents: 2500,
			DepositID: uuid.NullUUID{UUID: request, Valid: true}, InitiatedBy: ana.ID, Key: request, TraceID: traceID})
		c.wantHash(t, id, requestHash)
		c.wantBalance(t, wallet, 2540)

		c.wantCallFails(t, worker, request, c.CreditDeposit)
		c.wantBalance(t, wallet, 2540)
	}
}

// wantCallFails exige o erro na própria chamada, e não só no COMMIT.
func (c *contract) wantCallFails(t *testing.T, role string, request uuid.UUID,
	move func(context.Context, pgx.Tx, uuid.UUID, string) (uuid.UUID, error)) {
	t.Helper()
	called := errors.New("the call returned no error")
	err := c.in(t, role, func(tx pgx.Tx) error {
		if id, err := move(t.Context(), tx, request, traceID); err != nil {
			return err
		} else if id != uuid.Nil {
			t.Errorf("got transaction %s", id)
		}
		return called
	})
	if err == nil || errors.Is(err, called) || errors.Is(err, db.ErrUnavailable) {
		t.Errorf("got %v, want the call to refuse %s", err, request)
	}
}

func (c *contract) unknownRequest(t *testing.T) {
	c.wantCallFails(t, worker, uuid.New(), c.CreditDeposit)
	c.wantCallFails(t, admin, uuid.New(), c.Reverse)
}

// requestHash é o resumo de todos os pedidos de depósito e de estorno criados aqui.
var requestHash = sha256.Sum256(nil)

// requestReversal pede o estorno e o aprova com quantos administradores a regra pede, dois só acima de R$ 1.000,00. Não
// muda a situação: isso é de quem chama Reverse.
func (c *contract) requestReversal(t *testing.T, by *coretest.Person, transaction uuid.UUID) (id uuid.UUID) {
	t.Helper()
	var required int
	must(t, c.pools[api].QueryRow(t.Context(), `INSERT INTO reversal_requests (transaction_id, requested_by, reason, idempotency_key, request_hash, trace_id)
		VALUES ($1, $2, 'engano', $3, sha256(''), repeat('f', 32)) RETURNING id, required_approvals`, transaction, by.ID, uuid.New()).Scan(&id, &required))
	for _, by := range c.admins[:required] {
		_, err := c.pools[admin].Exec(t.Context(), "INSERT INTO reversal_approvals (request_id, admin_id) VALUES ($1, $2)", id, by.ID)
		must(t, err)
	}
	return id
}

// whole devolve a transação e os lançamentos dela inteiros, em texto.
func (c *contract) whole(t *testing.T, transaction uuid.UUID) (row string) {
	t.Helper()
	must(t, c.pg.Owner.QueryRow(t.Context(), `SELECT to_jsonb(t)::text ||
		(SELECT jsonb_agg(e ORDER BY id)::text FROM ledger_entries e WHERE transaction_id = t.id)
		FROM transactions t WHERE id = $1`, transaction).Scan(&row))
	return row
}

func (c *contract) reversalMirrors(t *testing.T) {
	ana, bia := c.ana, c.bia
	for _, tc := range []struct {
		cents               int64
		statusFirst, frozen bool
	}{
		{1500, true, false},
		{1500, false, false},
		{1500, true, true}, // o bloqueio não impede, de nenhum dos lados
		{200_000, true, false},
	} {
		a, b := c.wallet(t, ana, tc.cents), c.wallet(t, bia, 100)
		original := c.mustTransfer(t, params(ana, a, b, tc.cents))
		request := c.requestReversal(t, ana, original)
		before := c.whole(t, original)
		if tc.frozen {
			c.freeze(t, a, b)
		}
		id, err := c.settle(t, admin, "reversal_requests", "approved", request, tc.statusFirst, c.Reverse)
		if err != nil {
			t.Fatalf("%+v: %v", tc, err)
		}
		c.wantRecord(t, id, record{Type: "reversal", Status: "completed", Source: b, Destination: a, AmountCents: tc.cents,
			Reverses: uuid.NullUUID{UUID: original, Valid: true}, InitiatedBy: ana.ID, Key: request, TraceID: traceID})
		c.wantHash(t, id, requestHash)
		c.wantBalance(t, a, tc.cents)
		c.wantBalance(t, b, 100)
		if after := c.whole(t, original); after != before {
			t.Errorf("the original changed\nfrom %s\n  to %s", before, after)
		}

		c.wantCallFails(t, admin, request, c.Reverse)
		c.wantBalance(t, a, tc.cents)
	}
}

func (c *contract) reversalWithoutBalance(t *testing.T) {
	ana, bia := c.ana, c.bia
	a, b := c.wallet(t, ana, 1500), c.wallet(t, bia, 0)
	request := c.requestReversal(t, ana, c.mustTransfer(t, params(ana, a, b, 1500)))
	c.mustTransfer(t, params(bia, b, c.wallet(t, bia, 0), 1))
	_, err := c.settle(t, admin, "reversal_requests", "approved", request, true, c.Reverse)
	wantConstraint(t, err, "wallet_not_negative") // quem aprova o reconhece e responde insufficient_funds
	c.wantBalance(t, a, 0)
	c.wantBalance(t, b, 1499)
}

// Cada processo só cria o seu tipo de movimento. A conferência é a primeira do COMMIT que não depende da situação do
// pedido, por isso ela fica como está.
func (c *contract) wrongRole(t *testing.T) {
	ana, bia := c.ana, c.bia
	a, b := c.wallet(t, ana, 5000), c.wallet(t, bia, 0)
	deposit := c.requestDeposit(t, ana, a, 100)
	reversal := c.requestReversal(t, ana, c.mustTransfer(t, params(ana, a, b, 1000)))
	rejected := params(ana, a, b, 1)
	rejected.RejectionCode = "insufficient_funds"
	transfer := func(p ledger.TransferParams) func(pgx.Tx) error {
		return func(tx pgx.Tx) error { _, err := c.Transfer(t.Context(), tx, p); return err }
	}
	for _, tc := range []struct {
		name  string
		roles []string
		call  func(pgx.Tx) error
	}{
		{"transfer", []string{worker, admin}, transfer(params(ana, a, b, 1))},
		{"rejected transfer", []string{worker, admin}, transfer(rejected)},
		{"deposit", []string{api, admin}, func(tx pgx.Tx) error {
			_, err := c.CreditDeposit(t.Context(), tx, deposit, traceID)
			return err
		}},
		{"reversal", []string{api, worker}, func(tx pgx.Tx) error {
			_, err := c.Reverse(t.Context(), tx, reversal, traceID)
			return err
		}},
	} {
		for _, role := range tc.roles {
			wantCode(t, tc.name+" as "+role, c.in(t, role, tc.call), "42501")
		}
	}
	c.wantBalance(t, a, 4000)
	c.wantBalance(t, b, 1000)
}

func (c *contract) lockReturns(t *testing.T) {
	ana, bia := c.ana, c.bia
	low, high := c.wallet(t, ana, 300), c.wallet(t, bia, 0)
	c.freeze(t, high)
	var provider int64
	must(t, c.pg.Owner.QueryRow(t.Context(), "SELECT balance_cents FROM accounts WHERE id = $1", settlement).Scan(&provider))
	var frozenAt time.Time
	must(t, c.pg.Owner.QueryRow(t.Context(), "SELECT frozen_at FROM accounts WHERE id = $1", high).Scan(&frozenAt))

	type account struct { // ledger.Account sem ponteiros, para comparar
		id, user uuid.UUID
		cents    int64
		frozen   int64 // em microssegundos; 0, livre
	}
	wantLow, wantHigh := account{low, ana.ID, 300, 0}, account{high, bia.ID, 0, frozenAt.UnixMicro()}
	for _, tc := range []struct {
		ids  []uuid.UUID
		want []account
	}{
		{[]uuid.UUID{low, high}, []account{wantLow, wantHigh}},
		{[]uuid.UUID{high, low}, []account{wantHigh, wantLow}},
		{[]uuid.UUID{high, settlement}, []account{wantHigh, {id: settlement, cents: provider}}},
		{[]uuid.UUID{low, low}, []account{wantLow, wantLow}},
	} {
		must(t, c.in(t, api, func(tx pgx.Tx) error {
			accounts, err := c.Lock(t.Context(), tx, tc.ids...)
			var got []account
			for _, a := range accounts {
				user := uuid.Nil
				if a.UserID != nil {
					user = *a.UserID
				}
				frozen := int64(0)
				if a.FrozenAt != nil {
					frozen = a.FrozenAt.UnixMicro()
				}
				got = append(got, account{a.ID, user, a.BalanceCents, frozen})
			}
			if err == nil && !slices.Equal(got, tc.want) {
				t.Errorf("Lock(%v)\n got %+v\nwant %+v", tc.ids, got, tc.want)
			}
			return err
		}))
	}

	for _, ids := range [][]uuid.UUID{{uuid.New()}, {low, uuid.New()}, {uuid.New(), low}} {
		err := c.in(t, api, func(tx pgx.Tx) error { _, err := c.Lock(t.Context(), tx, ids...); return err })
		if !errors.Is(err, ledger.ErrAccountNotFound) {
			t.Errorf("Lock(%v): got %v, want ErrAccountNotFound", ids, err)
		}
	}
}

// begin abre uma transação que o fim do teste desfaz.
func (c *contract) begin(t *testing.T, pool *pgxpool.Pool) pgx.Tx {
	t.Helper()
	tx, err := pool.Begin(t.Context())
	must(t, err)
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	return tx
}

// blocked executa call em tx e volta quando ela estiver esperando uma trava. O resultado sai no canal.
func (c *contract) blocked(t *testing.T, tx pgx.Tx, call func() error) <-chan error {
	t.Helper()
	result, pid := make(chan error, 1), tx.Conn().PgConn().PID()
	go func() { result <- call() }()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		select {
		case err := <-result:
			skipIfMissing(t, err)
			t.Fatalf("the call did not wait for the lock: %v", err)
		default:
		}
		var waiting bool
		must(t, c.pg.Owner.QueryRow(t.Context(), "SELECT cardinality(pg_blocking_pids($1)) > 0", pid).Scan(&waiting))
		if waiting {
			return result
		}
	}
	t.Fatal("the call neither waited for the lock nor returned")
	return nil
}

// db.InTx decide entre tentar de novo e responder 503 pelo SQLSTATE: um erro embrulhado sem %w viraria 500. A espera
// por uma trava é onde eles aparecem. Fora de db.InTx, que troca este por db.ErrUnavailable.
func (c *contract) errorsArriveWhole(t *testing.T) {
	a, b := c.wallet(t, c.ana, 1000), c.wallet(t, c.bia, 0)
	deposit := c.requestDeposit(t, c.ana, a, 10)
	reversal := c.requestReversal(t, c.ana, c.mustTransfer(t, params(c.ana, a, b, 10)))
	holder := c.begin(t, c.pg.Owner)
	_, err := holder.Exec(t.Context(), "SELECT FROM accounts WHERE id = $1 FOR UPDATE", a)
	must(t, err)
	for _, tc := range []struct {
		name, role string
		call       func(pgx.Tx) error
	}{
		{"Lock", api, func(tx pgx.Tx) error { _, err := c.Lock(t.Context(), tx, a, b); return err }},
		{"CreditDeposit", worker, func(tx pgx.Tx) error { _, err := c.CreditDeposit(t.Context(), tx, deposit, traceID); return err }},
		{"Reverse", admin, func(tx pgx.Tx) error { _, err := c.Reverse(t.Context(), tx, reversal, traceID); return err }},
	} {
		tx := c.begin(t, c.pools[tc.role])
		_, err := tx.Exec(t.Context(), "SET LOCAL statement_timeout = '100ms'")
		must(t, err)
		err = tc.call(tx)
		skipIfMissing(t, err)
		wantCode(t, tc.name, err, "57014")
	}
}

func (c *contract) lockIsCurrent(t *testing.T) {
	ana, bia := c.ana, c.bia
	a, b := c.wallet(t, ana, 1000), c.wallet(t, bia, 0)
	first, second := c.begin(t, c.pools[api]), c.begin(t, c.pools[api])
	_, err := c.Lock(t.Context(), first, a, b)
	skipIfMissing(t, err)
	must(t, err)
	_, err = c.Transfer(t.Context(), first, params(ana, a, b, 700))
	skipIfMissing(t, err)
	must(t, err)

	var accounts []ledger.Account
	result := c.blocked(t, second, func() (err error) {
		accounts, err = c.Lock(t.Context(), second, a)
		return err
	})
	must(t, first.Commit(t.Context()))
	must(t, <-result)
	if len(accounts) != 1 || accounts[0].BalanceCents != 300 {
		t.Errorf("after waiting: %+v, want a balance of 300", accounts)
	}
}

// Com a conta de menor id presa por outro, a de maior id tem de continuar livre: quem a travasse antes formaria um
// círculo com quem segue a ordem. Isto acha a ordem errada sem depender da sorte de um deadlock.
func (c *contract) lockOrder(t *testing.T) {
	ana, bia := c.ana, c.bia
	low, high := c.wallet(t, ana, 1000), c.wallet(t, bia, 1000) // uuidv7: a criada antes é a menor
	reversal := func(by *coretest.Person, from, to uuid.UUID) uuid.UUID {
		return c.requestReversal(t, by, c.mustTransfer(t, params(by, from, to, 10)))
	}
	lock := func(ids ...uuid.UUID) func(*testing.T, pgx.Tx) error {
		return func(t *testing.T, tx pgx.Tx) error { _, err := c.Lock(t.Context(), tx, ids...); return err }
	}
	reverse := func(request uuid.UUID) func(*testing.T, pgx.Tx) error {
		return func(t *testing.T, tx pgx.Tx) error {
			_, err := c.Reverse(t.Context(), tx, request, traceID)
			return err
		}
	}
	deposit := c.requestDeposit(t, ana, low, 10)
	for _, tc := range []struct {
		name, role  string
		held, other uuid.UUID
		call        func(*testing.T, pgx.Tx) error
	}{
		{"Lock, lowest first", api, low, high, lock(low, high)},
		{"Lock, highest first", api, low, high, lock(high, low)},
		{"Reverse, back to the lowest", admin, low, high, reverse(reversal(ana, low, high))},
		{"Reverse, back to the highest", admin, low, high, reverse(reversal(bia, high, low))},
		{"CreditDeposit", worker, settlement, low, func(t *testing.T, tx pgx.Tx) error {
			_, err := c.CreditDeposit(t.Context(), tx, deposit, traceID)
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			holder, tx := c.begin(t, c.pg.Owner), c.begin(t, c.pools[tc.role])
			_, err := holder.Exec(t.Context(), "SELECT FROM accounts WHERE id = $1 FOR UPDATE", tc.held)
			must(t, err)
			result := c.blocked(t, tx, func() error { return tc.call(t, tx) })
			if _, err := c.pg.Owner.Exec(t.Context(), "SELECT FROM accounts WHERE id = $1 FOR UPDATE NOWAIT", tc.other); err != nil {
				t.Errorf("waiting for the lowest id with the other account already locked: %v", err)
			}
			must(t, holder.Rollback(t.Context()))
			if err := <-result; err != nil {
				t.Errorf("after the wait: %v", err)
			}
		})
	}
}

// Esperar pela conta do provedor não prova que o crédito a travou: a chave estrangeira também espera, mas com uma trava
// que dois créditos dividem, e os saldos dos lançamentos sairiam fora de ordem. Com a carteira presa, o provedor já tem
// de estar fechado até para a chave estrangeira de outro.
func (c *contract) depositHoldsProvider(t *testing.T) {
	wallet := c.wallet(t, c.ana, 0)
	deposit := c.requestDeposit(t, c.ana, wallet, 10)
	holder, tx := c.begin(t, c.pg.Owner), c.begin(t, c.pools[worker])
	_, err := holder.Exec(t.Context(), "SELECT FROM accounts WHERE id = $1 FOR UPDATE", wallet)
	must(t, err)
	result := c.blocked(t, tx, func() error { _, err := c.CreditDeposit(t.Context(), tx, deposit, traceID); return err })
	_, err = c.pg.Owner.Exec(t.Context(), "SELECT FROM accounts WHERE id = $1 FOR KEY SHARE NOWAIT", settlement)
	wantCode(t, "locking the provider account while the deposit waits", err, "55P03")
	must(t, holder.Rollback(t.Context()))
	if err := <-result; err != nil {
		t.Errorf("after the wait: %v", err)
	}
}
