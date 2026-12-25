package payments

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"flowbank/core/internal/appapi"
	"flowbank/core/internal/identity/attempts"
	"flowbank/core/internal/session"
	"flowbank/core/internal/web"
	"flowbank/pkg/platform/db"
)

// Na ordem de appapi.Wallet.
const walletColumns = "balance_cents, created_at, frozen_at IS NOT NULL, id, name"

func (h AppHandler) wallets(ctx context.Context, sql string, args ...any) (wallets []appapi.Wallet, err error) {
	err = db.InTx(ctx, h.pool, func(tx pgx.Tx) error {
		rows, _ := tx.Query(ctx, sql, args...) // CollectRows devolve o erro
		wallets, err = pgx.CollectRows(rows, pgx.RowToStructByPos[appapi.Wallet])
		return err
	})
	return wallets, err
}

func (h AppHandler) ListWallets(ctx context.Context, _ appapi.ListWalletsRequestObject) (appapi.ListWalletsResponseObject, error) {
	s, _ := session.From(ctx) // o middleware só deixa passar com sessão
	wallets, err := h.wallets(ctx, "SELECT "+walletColumns+" FROM accounts WHERE user_id = $1 ORDER BY created_at, id", s.UserID)
	if err != nil {
		return nil, err
	}
	return appapi.ListWallets200JSONResponse{Items: wallets}, nil
}

func (h AppHandler) CreateWallet(ctx context.Context, req appapi.CreateWalletRequestObject) (appapi.CreateWalletResponseObject, error) {
	s, _ := session.From(ctx)
	name, problem := web.Text(req.Body.Name, 1, 50)
	if problem != "" {
		return nil, web.Invalid(web.Field{Name: "name", Message: problem})
	}
	wallets, err := h.wallets(ctx, "INSERT INTO accounts (user_id, name) VALUES ($1, $2) RETURNING "+walletColumns, s.UserID, name)
	if err != nil {
		return nil, err
	}
	return appapi.CreateWallet201JSONResponse(wallets[0]), nil
}

func (h AppHandler) GetWallet(ctx context.Context, req appapi.GetWalletRequestObject) (appapi.GetWalletResponseObject, error) {
	s, _ := session.From(ctx)
	wallets, err := h.wallets(ctx, "SELECT "+walletColumns+" FROM accounts WHERE id = $1 AND user_id = $2", req.WalletId, s.UserID)
	if err != nil {
		return nil, err
	}
	if len(wallets) == 0 {
		return nil, web.ErrNotFound
	}
	return appapi.GetWallet200JSONResponse(wallets[0]), nil
}

func (h AppHandler) GetRecipient(ctx context.Context, req appapi.GetRecipientRequestObject) (appapi.GetRecipientResponseObject, error) {
	s, _ := session.From(ctx)
	var name string
	err := db.InTx(ctx, h.pool, func(tx pgx.Tx) error {
		if _, err := attempts.Count(ctx, tx, "app", attempts.RecipientLookup, s.UserID.String()); err != nil {
			return err
		}
		// A conta do provedor não tem dono, e por isso não aparece.
		err := tx.QueryRow(ctx, "SELECT display_name FROM accounts a JOIN users u ON u.id = a.user_id WHERE a.id = $1", req.WalletId).Scan(&name)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // um erro aqui desfaria a contagem
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if name == "" {
		return nil, web.ErrNotFound
	}
	return appapi.GetRecipient200JSONResponse{DisplayName: name, WalletId: req.WalletId}, nil
}
