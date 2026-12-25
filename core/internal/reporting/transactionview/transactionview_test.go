package transactionview_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"flowbank/core/internal/appapi"
	"flowbank/core/internal/coretest"
	"flowbank/core/internal/ledger"
	"flowbank/core/internal/ledger/ledgertest"
	"flowbank/core/internal/reporting/transactionview"
	"flowbank/core/internal/web"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/testkit"
)

const traceID = "00000000000000000000000000000001"

// scene é a Ana, com duas carteiras e dinheiro na primeira, a Bia, com uma, e o Caio, que não tem nada com elas.
type scene struct {
	pg                 *testkit.PG
	api, admin, worker *pgxpool.Pool
	ana, bia, caio     *coretest.Person
	a1, a2, b          uuid.UUID
}

func (s scene) with(t *testing.T) scene {
	t.Helper()
	s.ana, s.bia, s.caio = coretest.Customer(t, s.pg), coretest.Customer(t, s.pg), coretest.Customer(t, s.pg)
	s.a1, s.a2, s.b = coretest.Wallet(t, s.pg, s.ana.ID), coretest.Wallet(t, s.pg, s.ana.ID), coretest.Wallet(t, s.pg, s.bia.ID)
	for id, name := range map[uuid.UUID]string{s.a1: "Principal", s.a2: "Viagem", s.b: "Segredo da Bia"} {
		if _, err := s.pg.Owner.Exec(t.Context(), "UPDATE accounts SET name = $2 WHERE id = $1", id, name); err != nil {
			t.Fatal(err)
		}
	}
	coretest.Fund(t, s.pg, s.a1, 100_000)
	return s
}

// send transfere 1 real da primeira carteira da Ana; com rejection, a transação nasce rejeitada.
func (s scene) send(t *testing.T, to uuid.UUID, rejection string) (id uuid.UUID) {
	t.Helper()
	if err := db.InTx(t.Context(), s.api, func(tx pgx.Tx) (err error) {
		id, err = ledgertest.Fake.Transfer(t.Context(), tx, ledger.TransferParams{InitiatedBy: s.ana.ID, SourceID: s.a1, DestinationID: to,
			AmountCents: 100, IdempotencyKey: uuid.New(), TraceID: traceID, RejectionCode: rejection})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

func request(t *testing.T, tx pgx.Tx, who, transaction uuid.UUID) (id uuid.UUID, err error) {
	t.Helper()
	err = tx.QueryRow(t.Context(), `INSERT INTO reversal_requests (transaction_id, requested_by, reason, idempotency_key, request_hash, trace_id)
		VALUES ($1, $2, 'engano', gen_random_uuid(), sha256(''), $3) RETURNING id`, transaction, who, traceID).Scan(&id)
	return id, err
}

// requested é uma transferência à Bia com um pedido de estorno em aberto.
func (s scene) requested(t *testing.T) (transaction, req uuid.UUID) {
	t.Helper()
	transaction = s.send(t, s.b, "")
	if err := db.InTx(t.Context(), s.api, func(tx pgx.Tx) (err error) {
		req, err = request(t, tx, s.ana.ID, transaction)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return transaction, req
}

func exec(t *testing.T, p *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if tag, err := p.Exec(t.Context(), sql, args...); err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("%s: %v, %v", sql, tag, err)
	}
}

func (s scene) load(t *testing.T, viewer *coretest.Person, ids ...uuid.UUID) []appapi.Transaction {
	t.Helper()
	got, err := transactionview.Load(t.Context(), s.api, viewer.ID, ids...)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func (s scene) deposit(t *testing.T) (id uuid.UUID) {
	t.Helper()
	if err := s.pg.Owner.QueryRow(t.Context(), "SELECT id FROM transactions WHERE type = 'deposit' AND destination_account_id = $1", s.a1).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func own(name string, wallet uuid.UUID) appapi.Party {
	return appapi.Party{Kind: appapi.OwnWallet, Label: name, WalletId: &wallet}
}

func same(a, b appapi.Party) bool {
	return a.Kind == b.Kind && a.Label == b.Label && (a.WalletId == nil) == (b.WalletId == nil) && (a.WalletId == nil || *a.WalletId == *b.WalletId)
}

func TestLoad(t *testing.T) {
	pg := testkit.Postgres(t, "core")
	pool := func(role string) *pgxpool.Pool { return pg.Pool(t, db.Config{Database: "flowbank", Role: role}) }
	base := scene{pg: pg, api: pool("core_api"), admin: pool("core_admin"), worker: pool("core_worker")}

	t.Run("who sees what", func(t *testing.T) {
		s := base.with(t)
		deposit, sent, between, rejected := s.deposit(t), s.send(t, s.b, ""), s.send(t, s.a2, ""), s.send(t, s.b, "wallet_frozen")
		ana, bia := appapi.Party{Kind: appapi.OtherUser, Label: s.ana.Name}, appapi.Party{Kind: appapi.OtherUser, Label: s.bia.Name}
		type view struct {
			id                  uuid.UUID
			source, destination appapi.Party
		}
		for name, tc := range map[string]struct {
			viewer *coretest.Person
			want   []view
			hidden []string // do outro lado
		}{
			"who sent": {s.ana, []view{
				{rejected, own("Principal", s.a1), bia},
				{deposit, appapi.Party{Kind: appapi.Provider, Label: "Provedor de pagamentos"}, own("Principal", s.a1)},
				{between, own("Principal", s.a1), own("Viagem", s.a2)},
				{sent, own("Principal", s.a1), bia},
			}, []string{s.b.String(), s.bia.ID.String(), s.bia.Email, "Segredo"}},
			"who received": {s.bia, []view{{sent, ana, own("Segredo da Bia", s.b)}},
				[]string{s.a1.String(), s.a2.String(), s.ana.ID.String(), s.ana.Email, "Principal"}},
			"a third person": {s.caio, nil, nil},
		} {
			// Fora da ordem dos ids, com um que não existe: a resposta segue a ordem pedida.
			got := s.load(t, tc.viewer, rejected, uuid.New(), deposit, between, sent)
			if len(got) != len(tc.want) {
				t.Errorf("%s: sees %d transactions, want %d", name, len(got), len(tc.want))
				continue
			}
			for i, want := range tc.want {
				if got[i].Id != want.id || !same(got[i].Source, want.source) || !same(got[i].Destination, want.destination) {
					t.Errorf("%s: transaction %d is %+v, want %+v", name, i, got[i], want)
				}
			}
			raw, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			for _, hidden := range tc.hidden {
				if strings.Contains(string(raw), hidden) {
					t.Errorf("%s: the answer shows %q of the other side: %s", name, hidden, raw)
				}
			}
		}
		if got := s.load(t, s.ana, rejected)[0]; got.Status != "rejected" || got.RejectionCode == nil || *got.RejectionCode != "wallet_frozen" ||
			got.Type != "transfer" || got.AmountCents != 100 || time.Since(got.CreatedAt).Abs() > time.Minute {
			t.Errorf("rejected: got %+v", got)
		}
		if got := s.load(t, s.ana); got == nil || len(got) != 0 {
			t.Errorf("no ids: got %#v, want an empty list, which is not null in JSON", got)
		}
	})

	t.Run("inside the transaction that writes", func(t *testing.T) {
		s := base.with(t)
		if err := db.InTx(t.Context(), s.api, func(tx pgx.Tx) error {
			id, err := ledgertest.Fake.Transfer(t.Context(), tx, ledger.TransferParams{InitiatedBy: s.ana.ID, SourceID: s.a1, DestinationID: s.b,
				AmountCents: 100, IdempotencyKey: uuid.New(), TraceID: traceID})
			if err != nil {
				return err
			}
			got, err := transactionview.Load(t.Context(), tx, s.ana.ID, id)
			if err == nil && (len(got) != 1 || got[0].Id != id) {
				t.Errorf("got %+v before the COMMIT", got)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("requestable exactly when the database accepts the request", func(t *testing.T) {
		s := base.with(t)
		boss := coretest.Admin(t, pg)
		ids := map[string]uuid.UUID{}
		var overdue uuid.UUID
		// Do mais antigo para o mais novo, como At pede.
		coretest.At(t, pg, time.Now().Add(-2161*time.Hour), func() { ids["90 days ago"] = s.send(t, s.b, "") })
		coretest.At(t, pg, time.Now().Add(-2159*time.Hour), func() { ids["almost 90 days ago"] = s.send(t, s.b, "") })
		coretest.At(t, pg, time.Now().Add(-8*24*time.Hour), func() {
			ids["expired request"], overdue = s.requested(t)
			ids["overdue request, not marked"], _ = s.requested(t)
		})
		exec(t, s.worker, "UPDATE reversal_requests SET status = 'expired', decided_at = now() WHERE id = $1", overdue)
		var denied uuid.UUID
		ids["denied request"], denied = s.requested(t)
		exec(t, s.admin, "UPDATE reversal_requests SET status = 'denied', denied_by = $2, denial_reason = 'x', decided_at = now() WHERE id = $1", denied, boss.ID)
		ids["open request"], _ = s.requested(t)
		ids["deposit"], ids["recent"], ids["own wallets"], ids["rejected"] = s.deposit(t), s.send(t, s.b, ""), s.send(t, s.a2, ""), s.send(t, s.b, "wallet_frozen")

		requestable := []string{"almost 90 days ago", "expired request", "recent"}
		undo := errors.New("undo")
		for who, viewer := range map[string]*coretest.Person{"who sent": s.ana, "who received": s.bia, "a third person": s.caio} {
			for name, id := range ids {
				err := pgx.BeginFunc(t.Context(), s.api, func(tx pgx.Tx) error {
					if _, err := request(t, tx, viewer.ID, id); err != nil {
						return err
					}
					return undo
				})
				accepted := errors.Is(err, undo)
				if want := who == "who sent" && slices.Contains(requestable, name); accepted != want {
					t.Errorf("%s, %s: the database says %v, want accepted = %v", who, name, err, want)
				}
				got := s.load(t, viewer, id)
				if shown := len(got) == 1 && got[0].ReversalRequestable; shown != accepted {
					t.Errorf("%s, %s: requestable = %v, but the database says %v", who, name, shown, err)
				}
			}
		}
	})

	t.Run("completed reversal", func(t *testing.T) {
		s := base.with(t)
		boss := coretest.Admin(t, pg)
		original, req := s.requested(t)
		var back uuid.UUID
		if err := pgx.BeginFunc(t.Context(), s.admin, func(tx pgx.Tx) (err error) {
			if _, err = tx.Exec(t.Context(), "INSERT INTO reversal_approvals (request_id, admin_id) VALUES ($1, $2)", req, boss.ID); err != nil {
				return err
			}
			if back, err = ledgertest.Fake.Reverse(t.Context(), tx, req, traceID); err != nil {
				return err
			}
			_, err = tx.Exec(t.Context(), "UPDATE reversal_requests SET status = 'approved', decided_at = now() WHERE id = $1", req)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		for name, tc := range map[string]struct {
			viewer        *coretest.Person
			sender, taker appapi.Party // da original
		}{
			"who sent":     {s.ana, own("Principal", s.a1), appapi.Party{Kind: appapi.OtherUser, Label: s.bia.Name}},
			"who received": {s.bia, appapi.Party{Kind: appapi.OtherUser, Label: s.ana.Name}, own("Segredo da Bia", s.b)},
		} {
			got := s.load(t, tc.viewer, back, original)
			if len(got) != 2 {
				t.Fatalf("%s: sees %d, want the reversal and the original", name, len(got))
			}
			reversal, first := got[0], got[1]
			if reversal.Type != "reversal" || reversal.ReversesTransactionId == nil || *reversal.ReversesTransactionId != original ||
				reversal.ReversedByTransactionId != nil || !same(reversal.Source, tc.taker) || !same(reversal.Destination, tc.sender) {
				t.Errorf("%s: reversal %+v", name, reversal)
			}
			if first.ReversedByTransactionId == nil || *first.ReversedByTransactionId != back || first.ReversesTransactionId != nil ||
				!same(first.Source, tc.sender) || !same(first.Destination, tc.taker) {
				t.Errorf("%s: original %+v", name, first)
			}
			if reversal.ReversalRequestable || first.ReversalRequestable {
				t.Errorf("%s: requestable after the reversal", name)
			}
		}
	})

	// As duas consultas são o molde das de reporting: nada se repete nem falta, mesmo com uma transferência nova no meio.
	for name, sql := range map[string]string{
		"pages of the history": `SELECT id FROM transactions WHERE source_account_id = $1 AND id < $2 ORDER BY id DESC LIMIT $3`,
		// A ordem é a do lançamento; o cursor, o id da transação, que aparece uma só vez por carteira.
		"pages of the statement": `SELECT transaction_id FROM ledger_entries WHERE account_id = $1
			AND ($2 = 'ffffffff-ffff-ffff-ffff-ffffffffffff'::uuid OR id < (SELECT id FROM ledger_entries WHERE account_id = $1 AND transaction_id = $2))
			ORDER BY id DESC LIMIT $3`,
	} {
		t.Run(name, func(t *testing.T) {
			s := base.with(t)
			var want []uuid.UUID
			if name == "pages of the statement" {
				want = append(want, s.deposit(t))
			}
			for len(want) < 7 {
				want = append(want, s.send(t, s.b, ""))
			}
			slices.Reverse(want)
			var seen []uuid.UUID
			var cursor *string
			for page := 1; page == 1 || cursor != nil; page++ {
				before, size, err := web.Page(cursor, new(3))
				if err != nil || page > 3 {
					t.Fatalf("page %d: %v", page, err)
				}
				rows, _ := s.api.Query(t.Context(), sql, s.a1, before, size+1) // CollectRows devolve o erro
				ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
				if err != nil {
					t.Fatal(err)
				}
				ids, cursor = web.Cut(ids, size, func(id uuid.UUID) uuid.UUID { return id })
				seen = append(seen, ids...)
				s.send(t, s.b, "")
			}
			if !slices.Equal(seen, want) {
				t.Errorf("the pages have %v, want %v", seen, want)
			}
		})
	}
}
