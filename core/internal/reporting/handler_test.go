package reporting_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"flowbank/core/internal/appapi"
	"flowbank/core/internal/coretest"
	"flowbank/core/internal/ledger"
	"flowbank/core/internal/ledger/ledgertest"
	"flowbank/core/internal/reporting"
	"flowbank/core/internal/session"
	"flowbank/core/internal/web"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/testkit"
)

const traceID = "00000000000000000000000000000001"

// scene é a Ana, com duas carteiras e R$ 1.000,00 na primeira, e a Bia, com uma e outro tanto.
type scene struct {
	pg                 *testkit.PG
	api, admin, worker *pgxpool.Pool
	h                  reporting.AppHandler
	ana, bia           *coretest.Person
	a1, a2, b          uuid.UUID
}

func (s scene) with(t *testing.T) scene {
	t.Helper()
	s.ana, s.bia = coretest.Customer(t, s.pg), coretest.Customer(t, s.pg)
	s.a1, s.a2, s.b = coretest.Wallet(t, s.pg, s.ana.ID), coretest.Wallet(t, s.pg, s.ana.ID), coretest.Wallet(t, s.pg, s.bia.ID)
	coretest.Fund(t, s.pg, s.a1, 100_000)
	coretest.Fund(t, s.pg, s.b, 100_000)
	return s
}

func (s scene) transfer(t *testing.T, p ledger.TransferParams) (id uuid.UUID) {
	t.Helper()
	p.TraceID = traceID
	if p.IdempotencyKey == uuid.Nil {
		p.IdempotencyKey = uuid.New()
	}
	if err := db.InTx(t.Context(), s.api, func(tx pgx.Tx) (err error) {
		id, err = ledgertest.Fake.Transfer(t.Context(), tx, p)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

func (s scene) send(t *testing.T, from, to uuid.UUID, cents int64) uuid.UUID {
	t.Helper()
	owner := s.ana.ID
	if from == s.b {
		owner = s.bia.ID
	}
	return s.transfer(t, ledger.TransferParams{InitiatedBy: owner, SourceID: from, DestinationID: to, AmountCents: cents})
}

func (s scene) reject(t *testing.T, from, to uuid.UUID) uuid.UUID {
	t.Helper()
	owner := s.ana.ID
	if from == s.b {
		owner = s.bia.ID
	}
	return s.transfer(t, ledger.TransferParams{InitiatedBy: owner, SourceID: from, DestinationID: to, AmountCents: 1, RejectionCode: "insufficient_funds"})
}

// today devolve o dia de São Paulo, pelo relógio do banco. O painel conta a partir de hoje: no último minuto do dia, today
// espera a virada, para que a cena montada com ele não seja lida no dia seguinte.
func today(t *testing.T, pg *testkit.PG, zone *time.Location) (y int, m time.Month, d int) {
	t.Helper()
	var now time.Time
	if err := pg.Owner.QueryRow(t.Context(), "SELECT clock_timestamp()").Scan(&now); err != nil {
		t.Fatal(err)
	}
	soon := now.Add(time.Minute).In(zone)
	if soon.Day() != now.In(zone).Day() {
		time.Sleep(time.Minute)
	}
	return soon.Date()
}

func as(t *testing.T, p *coretest.Person) context.Context {
	return session.NewContext(t.Context(), session.Session{UserID: p.ID, Audience: "app", Stage: "full"})
}

func (s scene) list(t *testing.T, who *coretest.Person, p appapi.ListTransactionsParams) (ids []uuid.UUID, next *string) {
	t.Helper()
	res, err := s.h.ListTransactions(as(t, who), appapi.ListTransactionsRequestObject{Params: p})
	if err != nil {
		t.Fatal(err)
	}
	page, ok := res.(appapi.ListTransactions200JSONResponse)
	if !ok {
		t.Fatalf("got %T", res)
	}
	if page.Items == nil {
		t.Error("items is nil, which is null in JSON")
	}
	for _, item := range page.Items {
		ids = append(ids, item.Id)
	}
	return ids, page.NextCursor
}

func (s scene) statement(t *testing.T, who *coretest.Person, wallet uuid.UUID, p appapi.GetStatementParams) appapi.GetStatement200JSONResponse {
	t.Helper()
	res, err := s.h.GetStatement(as(t, who), appapi.GetStatementRequestObject{WalletId: wallet, Params: p})
	if err != nil {
		t.Fatal(err)
	}
	page, ok := res.(appapi.GetStatement200JSONResponse)
	if !ok {
		t.Fatalf("got %T", res)
	}
	return page
}

func (s scene) dashboard(t *testing.T, who *coretest.Person) appapi.GetDashboard200JSONResponse {
	t.Helper()
	res, err := s.h.GetDashboard(as(t, who), appapi.GetDashboardRequestObject{})
	if err != nil {
		t.Fatal(err)
	}
	page, ok := res.(appapi.GetDashboard200JSONResponse)
	if !ok {
		t.Fatalf("got %T", res)
	}
	return page
}

func wantProblem(t *testing.T, name string, err error, status int, field string) {
	t.Helper()
	var p web.Problem
	if !errors.As(err, &p) || p.Status != status || field != "" && (len(p.Fields) != 1 || p.Fields[0].Name != field) {
		t.Errorf("%s: got %v, want %d %s", name, err, status, field)
	}
}

func TestReporting(t *testing.T) {
	pg := testkit.Postgres(t, "core")
	pool := func(role string) *pgxpool.Pool { return pg.Pool(t, db.Config{Database: "flowbank", Role: role}) }
	base := scene{pg: pg, api: pool("core_api"), admin: pool("core_admin"), worker: pool("core_worker")}
	var err error
	if base.h, err = reporting.NewAppHandler(base.api); err != nil {
		t.Fatal(err)
	}

	t.Run("history and its filters", func(t *testing.T) {
		s := base.with(t)
		fundA, _ := s.list(t, s.ana, appapi.ListTransactionsParams{})
		if len(fundA) != 1 {
			t.Fatalf("after funding: %v", fundA)
		}
		key := uuid.New()
		sent := s.transfer(t, ledger.TransferParams{InitiatedBy: s.ana.ID, SourceID: s.a1, DestinationID: s.b, AmountCents: 100, IdempotencyKey: key})
		between := s.send(t, s.a1, s.a2, 100)
		rejected := s.reject(t, s.a1, s.b)
		received := s.send(t, s.b, s.a2, 100)
		s.reject(t, s.b, s.a1) // a Ana não a vê

		for name, tc := range map[string]struct {
			who  *coretest.Person
			p    appapi.ListTransactionsParams
			want []uuid.UUID
		}{
			"all":                  {s.ana, appapi.ListTransactionsParams{}, []uuid.UUID{received, rejected, between, sent, fundA[0]}},
			"second wallet":        {s.ana, appapi.ListTransactionsParams{WalletId: &s.a2}, []uuid.UUID{received, between}},
			"type and status":      {s.ana, appapi.ListTransactionsParams{Type: new(appapi.TransactionType("transfer")), Status: new(appapi.TransactionStatus("rejected"))}, []uuid.UUID{rejected}},
			"deposits":             {s.ana, appapi.ListTransactionsParams{Type: new(appapi.TransactionType("deposit"))}, fundA},
			"by key":               {s.ana, appapi.ListTransactionsParams{IdempotencyKey: &key}, []uuid.UUID{sent}},
			"by key, other wallet": {s.ana, appapi.ListTransactionsParams{IdempotencyKey: &key, WalletId: &s.a2}, nil},
			"key of another":       {s.bia, appapi.ListTransactionsParams{IdempotencyKey: &key}, nil},
			"unknown key":          {s.ana, appapi.ListTransactionsParams{IdempotencyKey: new(uuid.New())}, nil},
		} {
			if got, next := s.list(t, tc.who, tc.p); !slices.Equal(got, tc.want) || next != nil {
				t.Errorf("%s: got %v (next %v), want %v", name, got, next, tc.want)
			}
		}

		for name, wallet := range map[string]uuid.UUID{"wallet of another": s.b, "unknown wallet": uuid.New()} {
			_, err := s.h.ListTransactions(as(t, s.ana), appapi.ListTransactionsRequestObject{Params: appapi.ListTransactionsParams{WalletId: &wallet}})
			wantProblem(t, name, err, 404, "")
		}
		for field, p := range map[string]appapi.ListTransactionsParams{
			"limit":  {Limit: new(101)},
			"cursor": {Cursor: new("x")},
			"type":   {Type: new(appapi.TransactionType("gift"))},
			"status": {Status: new(appapi.TransactionStatus("pending"))},
		} {
			_, err := s.h.ListTransactions(as(t, s.ana), appapi.ListTransactionsRequestObject{Params: p})
			wantProblem(t, field, err, 422, field)
		}

		res, err := s.h.GetTransaction(as(t, s.ana), appapi.GetTransactionRequestObject{TransactionId: sent})
		if got, ok := res.(appapi.GetTransaction200JSONResponse); err != nil || !ok || got.Id != sent || got.AmountCents != 100 {
			t.Errorf("get: %+v, %v", res, err)
		}
		for name, id := range map[string]uuid.UUID{"of others": fundA[0], "unknown": uuid.New()} {
			_, err := s.h.GetTransaction(as(t, s.bia), appapi.GetTransactionRequestObject{TransactionId: id})
			wantProblem(t, name, err, 404, "")
		}
	})

	// As rejeitadas que a Bia mandou para a Ana são candidatas na consulta dos ids, mas não aparecem: a página enche assim mesmo.
	t.Run("pages stay full and stable with new items in the middle", func(t *testing.T) {
		s := base.with(t)
		want, _ := s.list(t, s.ana, appapi.ListTransactionsParams{})
		for i := range 6 {
			from, to := s.a1, s.b
			if i%2 == 0 {
				to = s.a2 // entre carteiras próprias: aparece uma vez só
			}
			want = slices.Insert(want, 0, s.send(t, from, to, 1))
			for range i {
				s.reject(t, s.b, s.a1)
			}
		}
		var seen []uuid.UUID
		p := appapi.ListTransactionsParams{Limit: new(3)}
		for page := 1; ; page++ {
			ids, next := s.list(t, s.ana, p)
			seen = append(seen, ids...)
			if next == nil {
				break
			}
			if len(ids) != 3 || page > 3 {
				t.Fatalf("page %d has %v and goes on", page, ids)
			}
			p.Cursor = next
			s.send(t, s.a1, s.b, 1)
		}
		if !slices.Equal(seen, want) {
			t.Errorf("the pages have %v, want %v", seen, want)
		}
	})

	t.Run("statement", func(t *testing.T) {
		s := base.with(t)
		s.send(t, s.a1, s.b, 700)
		s.transfer(t, ledger.TransferParams{InitiatedBy: s.bia.ID, SourceID: s.b, DestinationID: s.a1, AmountCents: 300, Description: new("pizza")})
		s.send(t, s.a1, s.a2, 50)
		s.reject(t, s.a1, s.b)

		all := s.statement(t, s.ana, s.a1, appapi.GetStatementParams{})
		type line struct {
			amount, balance int64
			label           string
		}
		want := []line{{-50, 99_550, "Carteira"}, {300, 99_600, s.bia.Name}, {-700, 99_300, s.bia.Name}, {100_000, 100_000, "Provedor de pagamentos"}}
		var got []line
		var sum int64
		for _, e := range slices.Backward(all.Items) {
			if sum += e.AmountCents; sum != e.BalanceAfterCents {
				t.Errorf("balance after %v is %d, the lines add up to %d", e.TransactionId, e.BalanceAfterCents, sum)
			}
		}
		for _, e := range all.Items {
			got = append(got, line{e.AmountCents, e.BalanceAfterCents, e.CounterpartyLabel})
		}
		if !slices.Equal(got, want) || all.NextCursor != nil {
			t.Fatalf("got %v, want %v", got, want)
		}
		if e := all.Items[1]; e.Type != "transfer" || e.Description == nil || *e.Description != "pizza" || time.Since(e.CreatedAt).Abs() > time.Minute {
			t.Errorf("entry: %+v", e)
		}

		var seen []uuid.UUID
		p := appapi.GetStatementParams{Limit: new(3)}
		for page := 1; page <= 3; page++ {
			res := s.statement(t, s.ana, s.a1, p)
			for _, e := range res.Items {
				seen = append(seen, e.TransactionId)
			}
			if p.Cursor = res.NextCursor; p.Cursor == nil {
				break
			}
			s.send(t, s.a1, s.b, 1)
		}
		var first []uuid.UUID
		for _, e := range all.Items {
			first = append(first, e.TransactionId)
		}
		if !slices.Equal(seen, first) {
			t.Errorf("the pages have %v, want %v", seen, first)
		}
		// Um id que não é do extrato não mostra nada.
		if res := s.statement(t, s.ana, s.a1, appapi.GetStatementParams{Cursor: new(uuid.NewString())}); res.Items == nil || len(res.Items) != 0 {
			t.Errorf("unknown cursor: %+v", res)
		}

		for name, wallet := range map[string]uuid.UUID{"wallet of another": s.b, "unknown wallet": uuid.New()} {
			_, err := s.h.GetStatement(as(t, s.ana), appapi.GetStatementRequestObject{WalletId: wallet})
			wantProblem(t, name, err, 404, "")
		}
		_, err := s.h.GetStatement(as(t, s.ana), appapi.GetStatementRequestObject{WalletId: s.a1, Params: appapi.GetStatementParams{Limit: new(0)}})
		wantProblem(t, "limit", err, 422, "limit")
		day := func(d int) *openapi_types.Date {
			return &openapi_types.Date{Time: time.Date(2026, 12, d, 0, 0, 0, 0, time.UTC)}
		}
		_, err = s.h.GetStatement(as(t, s.ana), appapi.GetStatementRequestObject{WalletId: s.a1, Params: appapi.GetStatementParams{From: day(2), To: day(1)}})
		wantProblem(t, "from after to", err, 422, "from")
		s.statement(t, s.ana, s.a1, appapi.GetStatementParams{From: day(1), To: day(1)})
	})

	t.Run("statement days are those of São Paulo", func(t *testing.T) {
		s := base.with(t)
		zone, err := time.LoadLocation("America/Sao_Paulo")
		if err != nil {
			t.Fatal(err)
		}
		y, m, d := time.Now().In(zone).AddDate(0, 0, -10).Date()
		at := func(day, hour, minute int) (id uuid.UUID) {
			coretest.At(t, s.pg, time.Date(y, m, day, hour, minute, 0, 0, zone), func() { id = s.send(t, s.a1, s.b, 1) })
			return id
		}
		at(d-1, 23, 59)
		start, end := at(d, 0, 0), at(d, 23, 59)
		at(d+1, 0, 0)

		day := &openapi_types.Date{Time: time.Date(y, m, d, 0, 0, 0, 0, time.UTC)} // como o código gerado lê
		var got []uuid.UUID
		for _, e := range s.statement(t, s.ana, s.a1, appapi.GetStatementParams{From: day, To: day}).Items {
			got = append(got, e.TransactionId)
		}
		if want := []uuid.UUID{end, start}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
		if n := len(s.statement(t, s.ana, s.a1, appapi.GetStatementParams{From: day}).Items); n != 4 {
			t.Errorf("from only: %d lines, want 3 transfers and the funding", n)
		}
		if n := len(s.statement(t, s.ana, s.a1, appapi.GetStatementParams{To: day}).Items); n != 3 {
			t.Errorf("to only: %d lines, want 3 transfers", n)
		}
	})

	// O painel conta pelo dia em que a transferência começou (business_day); o extrato, pelo dia em que foi gravada.
	t.Run("start day and write day around the 30th day", func(t *testing.T) {
		zone, err := time.LoadLocation("America/Sao_Paulo")
		if err != nil {
			t.Fatal(err)
		}
		y, m, d := today(t, base.pg, zone) // antes de with, que já credita hoje
		s := base.with(t)
		date := func(daysAgo int) time.Time { return time.Date(y, m, d-daysAgo, 0, 0, 0, 0, time.UTC) }
		// Começa no dia anterior e é gravada um segundo depois da meia-noite de writtenAgo.
		cross := func(writtenAgo int, cents int64) (id uuid.UUID) {
			coretest.At(t, s.pg, time.Date(y, m, d-writtenAgo, 0, 0, 1, 0, zone), func() {
				if err := pgx.BeginFunc(t.Context(), s.pg.Owner, func(tx pgx.Tx) error {
					if err := tx.QueryRow(t.Context(), `
						INSERT INTO transactions (type, status, source_account_id, destination_account_id, amount_cents, initiated_by,
						                          idempotency_key, request_hash, trace_id, business_day)
						VALUES ('transfer', 'completed', $1, $2, $3, $4, gen_random_uuid(), sha256(''), $5, $6) RETURNING id`,
						s.a1, s.b, cents, s.ana.ID, traceID, date(writtenAgo+1)).Scan(&id); err != nil {
						return err
					}
					_, err := tx.Exec(t.Context(), `INSERT INTO ledger_entries (transaction_id, account_id, amount_cents)
						VALUES ($1, $2, -$4::bigint), ($1, $3, $4)`, id, s.a1, s.b, cents)
					return err
				}); err != nil {
					t.Fatal(err)
				}
			})
			return id
		}
		before := cross(29, 7)  // começou em D−30
		inside := cross(28, 11) // começou em D−29, o primeiro dia do painel

		got := s.dashboard(t, s.ana)
		if got.OutCents != 11 || got.Days[0].OutCents != 11 || got.Days[1].OutCents != 0 || !got.Days[0].Date.Equal(date(29)) {
			t.Errorf("dashboard: out %d, first days %+v", got.OutCents, got.Days[:2])
		}
		for daysAgo, want := range map[int]uuid.UUID{29: before, 28: inside} {
			day := &openapi_types.Date{Time: date(daysAgo)}
			res := s.statement(t, s.ana, s.a1, appapi.GetStatementParams{From: day, To: day, Limit: new(1)})
			if len(res.Items) != 1 || res.Items[0].TransactionId != want || res.NextCursor != nil {
				t.Errorf("statement %d days ago: %+v, want %v", daysAgo, res.Items, want)
			}
		}
	})

	t.Run("dashboard", func(t *testing.T) {
		zone, err := time.LoadLocation("America/Sao_Paulo")
		if err != nil {
			t.Fatal(err)
		}
		y, m, d := today(t, base.pg, zone) // antes de with, que já credita hoje
		s := base.with(t)
		at := func(daysAgo, hour, minute int, cents int64) {
			coretest.At(t, s.pg, time.Date(y, m, d-daysAgo, hour, minute, 0, 0, zone), func() { s.send(t, s.a1, s.b, cents) })
		}
		at(30, 23, 59, 1) // fora
		at(29, 0, 0, 2)
		at(1, 23, 59, 4)

		// Hoje: o crédito do Fund, que a transação data de hoje, um depósito, um recebimento, um envio, um movimento próprio, uma recusa e um estorno do envio.
		var request uuid.UUID
		if err := s.pg.Owner.QueryRow(t.Context(), `INSERT INTO deposits (user_id, wallet_id, amount_cents, idempotency_key, request_hash, trace_id)
			VALUES ($1, $2, 1000, gen_random_uuid(), sha256(''), $3) RETURNING id`, s.ana.ID, s.a2, traceID).Scan(&request); err != nil {
			t.Fatal(err)
		}
		if err := db.InTx(t.Context(), s.worker, func(tx pgx.Tx) error {
			if _, err := tx.Exec(t.Context(), "UPDATE deposits SET status = 'credited' WHERE id = $1", request); err != nil {
				return err
			}
			_, err := ledgertest.Fake.CreditDeposit(t.Context(), tx, request, traceID)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		s.send(t, s.b, s.a1, 300)
		sent := s.send(t, s.a1, s.b, 50)
		s.send(t, s.a1, s.a2, 9999)
		s.reject(t, s.a1, s.b)
		boss := coretest.Admin(t, s.pg)
		var reversal uuid.UUID
		if err := s.api.QueryRow(t.Context(), `INSERT INTO reversal_requests (transaction_id, requested_by, reason, idempotency_key, request_hash, trace_id)
			VALUES ($1, $2, 'engano', gen_random_uuid(), sha256(''), $3) RETURNING id`, sent, s.ana.ID, traceID).Scan(&reversal); err != nil {
			t.Fatal(err)
		}
		if err := db.InTx(t.Context(), s.admin, func(tx pgx.Tx) error {
			if _, err := tx.Exec(t.Context(), "INSERT INTO reversal_approvals (request_id, admin_id) VALUES ($1, $2)", reversal, boss.ID); err != nil {
				return err
			}
			if _, err := ledgertest.Fake.Reverse(t.Context(), tx, reversal, traceID); err != nil {
				return err
			}
			_, err := tx.Exec(t.Context(), "UPDATE reversal_requests SET status = 'approved', decided_at = now() WHERE id = $1", reversal)
			return err
		}); err != nil {
			t.Fatal(err)
		}

		for name, tc := range map[string]struct {
			who            *coretest.Person
			total, in, out int64
			days           map[int][2]int64 // posição na lista: entradas, saídas
		}{
			"who sent":     {s.ana, 100_000 - 7 + 1000 + 300, 101_350, 56, map[int][2]int64{0: {0, 2}, 28: {0, 4}, 29: {101_350, 50}}},
			"who received": {s.bia, 100_000 + 7 - 300, 100_056, 350, map[int][2]int64{0: {2, 0}, 28: {4, 0}, 29: {100_050, 350}}},
		} {
			got := s.dashboard(t, tc.who)
			if got.TotalBalanceCents != tc.total || got.InCents != tc.in || got.OutCents != tc.out || len(got.Days) != 30 {
				t.Errorf("%s: total %d in %d out %d, %d days; want %d %d %d", name, got.TotalBalanceCents, got.InCents, got.OutCents, len(got.Days), tc.total, tc.in, tc.out)
				continue
			}
			for i, day := range got.Days {
				want := time.Date(y, m, d-29+i, 0, 0, 0, 0, time.UTC)
				if !day.Date.Equal(want) || [2]int64{day.InCents, day.OutCents} != tc.days[i] {
					t.Errorf("%s: day %d is %v %d/%d, want %v %v", name, i, day.Date, day.InCents, day.OutCents, want, tc.days[i])
				}
			}
		}

		nobody := s.dashboard(t, coretest.Customer(t, s.pg))
		raw, err := json.Marshal(nobody)
		if err != nil || nobody.TotalBalanceCents != 0 || nobody.InCents != 0 || nobody.OutCents != 0 || len(nobody.Days) != 30 {
			t.Errorf("without wallets: %s, %v", raw, err)
		}
	})
}
