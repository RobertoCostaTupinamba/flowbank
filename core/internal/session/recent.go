package session

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// RecentCode diz se esta sessão teve um código do aplicativo aceito há no máximo 5 minutos, pelo relógio do banco no
// momento da pergunta, e não no começo da transação, que pode ter esperado por uma trava.
//
// Só lê: não trava nada nem espera ninguém, e por isso pode vir depois das contas sem formar um ciclo com a ordem
// users, sessions. Se o encerramento da sessão, ou a troca do token, já foi confirmado, devolve ErrStale. Se ainda
// está em andamento, ou começa logo depois, responde pela sessão como estava: a operação vale como se tivesse vindo
// antes dele, mesmo que o COMMIT dela saia depois. Não confere os prazos da sessão, que são de Authenticate.
func RecentCode(ctx context.Context, tx pgx.Tx, s Session) (bool, error) {
	var recent bool
	err := tx.QueryRow(ctx, `
		SELECT COALESCE(strong_auth_at >= clock_timestamp() - interval '5 minutes', false)
		  FROM sessions WHERE token_hash = $1`, s.TokenHash[:]).Scan(&recent)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrStale
	}
	return recent, err
}
