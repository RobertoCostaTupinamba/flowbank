// Package attempts é o limite de tentativas, comum a todas as réplicas. É o único que escreve em auth_counters; quem
// limita uma operação, em qualquer módulo, chama Count.
package attempts

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"flowbank/core/internal/web"
)

// Rule é uma linha da tabela "Limite de tentativas" de docs/architecture/seguranca.md. Cada uma conta à parte.
type Rule struct {
	name   string
	limit  int
	window time.Duration
}

// O comentário diz o who de cada uma. O IP é o de web.ClientIP. O e-mail só vira chave depois de validado, com tamanho
// limitado, e em minúsculas: como foi digitado, cada variação teria o próprio contador, e um enorme ou com \x00 daria 500.
var (
	LoginByIPAndEmail = Rule{"login_ip_email", 5, time.Minute}    // IP + " " + e-mail
	LoginByIP         = Rule{"login_ip", 30, time.Minute}         // IP
	SecondFactor      = Rule{"second_factor", 5, 5 * time.Minute} // id da pessoa
	Registration      = Rule{"registration", 30, time.Minute}     // IP
	RecipientLookup   = Rule{"recipient_lookup", 60, time.Minute} // id da pessoa
	CustomerLookup    = Rule{"customer_lookup", 60, time.Minute}  // id do administrador
)

// Querier é o *pgxpool.Pool ou, para somar mais de um contador, a pgx.Tx de db.InTx.
type Querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Count soma uma tentativa de who e devolve o início da janela em que somou: quem desconta a tentativa que deu certo só
// desconta dessa. audience é "app" ou "admin", o público do processo; o banco recusa o do outro.
//
// No limite, não soma e devolve o web.Problem 429, com a espera em RetryAfter. Com dois contadores em uma transação,
// devolver esse erro à db.InTx desfaz também o que já foi somado no outro. Some LoginByIPAndEmail sempre antes de
// LoginByIP: na ordem trocada, dois logins podem esperar um pelo outro.
func Count(ctx context.Context, q Querier, audience string, rule Rule, who string) (windowStart time.Time, err error) {
	var refused bool
	var wait time.Duration
	// Um comando só: a linha fica travada entre conferir e somar.
	err = q.QueryRow(ctx, `
		INSERT INTO auth_counters AS c (audience, bucket) VALUES ($1, $2)
		ON CONFLICT (audience, bucket) DO UPDATE SET
			failures = CASE WHEN c.window_started_at <= now() - $4::interval THEN 1
			                WHEN c.failures < $3 THEN c.failures + 1 ELSE c.failures END,
			window_started_at = CASE WHEN c.window_started_at <= now() - $4::interval THEN now() ELSE c.window_started_at END
		RETURNING window_started_at,
			coalesce(old.failures >= $3 AND old.window_started_at > now() - $4::interval, false),
			least(window_started_at + $4::interval - now(), $4::interval)`, // a janela pode ter começado depois do now() daqui
		audience, rule.name+":"+who, rule.limit, rule.window).Scan(&windowStart, &refused, &wait)
	if err != nil {
		return time.Time{}, err
	}
	if refused {
		return time.Time{}, tooMany(wait)
	}
	return windowStart, nil
}

// Check recusa quem já está no limite, sem somar. É só um atalho, para não ocupar a fila da senha: muitos podem passar
// juntos por aqui, e quem decide é Count.
func Check(ctx context.Context, q Querier, audience string, rule Rule, who string) error {
	var wait time.Duration
	err := q.QueryRow(ctx, `
		SELECT least(window_started_at + $4::interval - now(), $4::interval) FROM auth_counters
		 WHERE audience = $1 AND bucket = $2 AND failures >= $3 AND window_started_at > now() - $4::interval`,
		audience, rule.name+":"+who, rule.limit, rule.window).Scan(&wait)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return tooMany(wait)
}

// Discount desfaz uma tentativa que deu certo, na janela que Count devolveu. Se a janela já virou, não há o que
// descontar: tirar da nova daria palpites a mais.
func Discount(ctx context.Context, p *pgxpool.Pool, audience string, rule Rule, who string, windowStart time.Time) error {
	_, err := p.Exec(ctx, `UPDATE auth_counters SET failures = failures - 1
		WHERE audience = $1 AND bucket = $2 AND window_started_at = $3 AND failures > 0`, audience, rule.name+":"+who, windowStart)
	return err
}

func tooMany(wait time.Duration) error {
	return web.Problem{Status: http.StatusTooManyRequests, Code: "rate_limited",
		Title: "Muitas tentativas. Espere um pouco e tente de novo.", RetryAfter: wait}
}
