// Package transactionview monta a Transaction do contrato do cliente. É o único lugar que decide quem vê uma transação,
// como cada lado aparece e se o estorno pode ser pedido.
package transactionview

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"flowbank/core/internal/appapi"
)

// Querier é o conjunto de conexões ou a transação do banco de quem chama.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// Load devolve as transações como viewer as vê, na ordem de ids. A que não existe e a que ele não pode ver ficam de
// fora, sem diferença entre as duas: a concluída é dos dois lados, e a rejeitada, só de quem a pediu.
func Load(ctx context.Context, q Querier, viewer uuid.UUID, ids ...uuid.UUID) ([]appapi.Transaction, error) {
	rows, err := q.Query(ctx, `
		SELECT t.id, t.type, t.status, t.rejection_code, t.amount_cents, t.description, t.reverses_transaction_id, t.created_at, r.id,
		       s.id, s.user_id, coalesce(CASE WHEN s.user_id = $1 THEN s.name ELSE su.display_name END, 'Provedor de pagamentos'),
		       d.id, d.user_id, coalesce(CASE WHEN d.user_id = $1 THEN d.name ELSE du.display_name END, 'Provedor de pagamentos'),
		       -- As mesmas condições de open_reversal_request e de reversal_requests_single.
		       t.type = 'transfer' AND t.status = 'completed' AND s.user_id = $1 AND d.user_id <> $1
		         AND t.created_at >= clock_timestamp() - interval '2160 hours'
		         AND NOT EXISTS (SELECT FROM reversal_requests WHERE transaction_id = t.id AND status <> 'expired')
		  FROM unnest($2::uuid[]) WITH ORDINALITY AS asked (id, place)
		  JOIN transactions t USING (id)
		  JOIN accounts s ON s.id = t.source_account_id LEFT JOIN users su ON su.id = s.user_id
		  JOIN accounts d ON d.id = t.destination_account_id LEFT JOIN users du ON du.id = d.user_id
		  LEFT JOIN transactions r ON r.reverses_transaction_id = t.id
		 WHERE CASE t.status WHEN 'completed' THEN $1 IN (s.user_id, d.user_id) ELSE t.initiated_by = $1 END
		 ORDER BY place`, viewer, ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (t appapi.Transaction, err error) {
		var source, destination side
		err = row.Scan(&t.Id, &t.Type, &t.Status, &t.RejectionCode, &t.AmountCents, &t.Description, &t.ReversesTransactionId, &t.CreatedAt,
			&t.ReversedByTransactionId, &source.wallet, &source.user, &source.label, &destination.wallet, &destination.user, &destination.label,
			&t.ReversalRequestable)
		t.Source, t.Destination = source.party(viewer), destination.party(viewer)
		return t, err
	})
}

type side struct {
	wallet uuid.UUID
	user   *uuid.UUID // nil na conta do provedor
	label  string
}

func (s side) party(viewer uuid.UUID) appapi.Party {
	switch {
	case s.user == nil:
		return appapi.Party{Kind: appapi.Provider, Label: s.label}
	case *s.user == viewer:
		return appapi.Party{Kind: appapi.OwnWallet, Label: s.label, WalletId: &s.wallet}
	}
	return appapi.Party{Kind: appapi.OtherUser, Label: s.label}
}
