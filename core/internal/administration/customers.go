package administration

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"flowbank/core/internal/adminapi"
	"flowbank/core/internal/identity/attempts"
	"flowbank/core/internal/identity/credential"
	"flowbank/core/internal/session"
	"flowbank/core/internal/web"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/platform/telemetry"
)

// FindCustomer acha zero ou um cliente por e-mail completo, id da pessoa ou id da carteira.
func (h AdminHandler) FindCustomer(ctx context.Context, req adminapi.FindCustomerRequestObject) (adminapi.FindCustomerResponseObject, error) {
	q, problem := web.Text(req.Params.Q, 3, 254)
	if problem != "" {
		return nil, web.Invalid(web.Field{Name: "q", Message: problem})
	}
	email, isEmail := credential.NormalizeEmail(q)
	id, err := uuid.Parse(q)
	if !isEmail && (err != nil || len(q) != 36) { // uuid.Parse aceita quaisquer dois caracteres em volta do id
		return nil, web.Invalid(web.Field{Name: "q", Message: "Digite o e-mail completo, o id da pessoa ou o id da carteira."})
	}
	var items []adminapi.Customer
	err = h.lookup(ctx, "search", func(tx pgx.Tx) (*uuid.UUID, error) {
		items = []adminapi.Customer{} // InTx pode repetir; e vazio sai como [], não null
		var c adminapi.Customer
		err := tx.QueryRow(ctx, `SELECT id, email, display_name, created_at FROM users
			WHERE role = 'customer' AND (email = $1 OR id = $2 OR id = (SELECT user_id FROM accounts WHERE id = $2))`,
			email, id).Scan(&c.Id, &c.Email, &c.DisplayName, &c.CreatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		items = append(items, c)
		return &c.Id, nil
	})
	if err != nil {
		return nil, err
	}
	return adminapi.FindCustomer200JSONResponse{Items: items}, nil
}

// GetCustomer devolve a ficha: dados, segundo fator, limite, usado hoje e carteiras, da mais antiga para a mais nova.
func (h AdminHandler) GetCustomer(ctx context.Context, req adminapi.GetCustomerRequestObject) (adminapi.GetCustomerResponseObject, error) {
	var d adminapi.CustomerDetail
	err := h.lookup(ctx, "profile", func(tx pgx.Tx) (*uuid.UUID, error) {
		d = adminapi.CustomerDetail{} // InTx pode repetir
		// core_admin não lê o segundo fator de clientes: só pergunta se existe. O usado hoje é o de identity.loadMe.
		c := &d.Customer
		err := tx.QueryRow(ctx, `
			SELECT u.id, u.email, u.display_name, u.created_at, u.daily_limit_cents, has_second_factor(u.id),
			       coalesce((SELECT used_cents FROM daily_usage d WHERE d.user_id = u.id AND d.kind = 'transfer'
			                 AND d.day = (now() AT TIME ZONE 'America/Sao_Paulo')::date), 0)
			  FROM users u WHERE u.id = $1 AND u.role = 'customer'`, req.UserId).
			Scan(&c.Id, &c.Email, &c.DisplayName, &c.CreatedAt, &d.DailyLimitCents, &d.SecondFactorEnabled, &d.DailyUsedCents)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		rows, _ := tx.Query(ctx, "SELECT id, name, balance_cents, frozen_at FROM accounts WHERE user_id = $1 ORDER BY id", req.UserId) // CollectRows devolve o erro
		d.Wallets, err = pgx.CollectRows(rows, pgx.RowToStructByName[adminapi.AdminWallet])
		return &c.Id, err
	})
	if err != nil {
		return nil, err
	}
	if d.Customer.Id == uuid.Nil { // só depois do COMMIT: a consulta sem resultado também conta e fica registrada
		return nil, web.ErrNotFound
	}
	return adminapi.GetCustomer200JSONResponse(d), nil
}

// lookup conta a consulta, deixa read buscar e registra quem foi achado, tudo na mesma transação: sem registro, não há
// resposta. Não achar ninguém não é erro de read, que desfaria a contagem e o registro.
func (h AdminHandler) lookup(ctx context.Context, view string, read func(pgx.Tx) (*uuid.UUID, error)) error {
	s, _ := session.From(ctx)
	return db.InTx(ctx, h.pool, func(tx pgx.Tx) error {
		if _, err := attempts.Count(ctx, tx, "admin", attempts.CustomerLookup, s.UserID.String()); err != nil {
			return err
		}
		customer, err := read(tx)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "SELECT record_security_event('customer_viewed', $1, $2, jsonb_build_object('view', $3::text), $4)",
			s.UserID, customer, view, telemetry.TraceID(ctx))
		return err
	})
}
