package session

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// StepUpAboveCents é o total do dia, para outras pessoas, a partir do qual uma transferência pede código do aplicativo,
// e o teto de quem não tem segundo fator há 24 horas.
const StepUpAboveCents = 100_000

// RecentCode diz se esta sessão teve um código do aplicativo aceito há no máximo 5 minutos. Sessão encerrada, vencida ou
// com o token trocado é ErrStale. Os dois prazos valem até o limite exato, pelo relógio do banco depois das esperas.
//
// Trava a chave da sessão até o fim da transação: quem a encerra ou troca o token só confirma depois da operação, ou
// confirma antes e ela recebe ErrStale. Renovar a inatividade continua possível.
//
// Pode vir depois das contas e do limite do dia: quem encerra uma sessão não os pede, e a chave estrangeira das
// transações trava users com FOR KEY SHARE, que não disputa com ele. Já quem também muda users, ou a trava com
// FOR SHARE, inclusive ao gravar em admin_actions, faz isso antes de chamar: a ordem é users, sessions.
func RecentCode(ctx context.Context, tx pgx.Tx, s Session) (bool, error) {
	tag, err := tx.Exec(ctx, "SELECT FROM sessions WHERE token_hash = $1 FOR KEY SHARE", s.TokenHash[:])
	if _, err := changed("", tag.RowsAffected(), err); err != nil {
		return false, err
	}
	// Em outro comando: no de cima, o relógio poderia ser lido antes da espera.
	var alive, recent bool
	err = tx.QueryRow(ctx, `
		SELECT expires_at >= clock.now, COALESCE(strong_auth_at >= clock.now - interval '5 minutes', false)
		  FROM sessions, (SELECT clock_timestamp() AS now) clock WHERE token_hash = $1`, s.TokenHash[:]).Scan(&alive, &recent)
	if err != nil {
		return false, err
	}
	if !alive {
		return false, ErrStale
	}
	return recent, nil
}
