// Package session cria, confere e encerra as sessões de clientes e administradores. O banco guarda só o SHA-256
// do token, e a política de cada papel separa as linhas dos dois públicos.
//
// Toda transação que mexe em credencial trava nesta ordem: users, sessions, recovery_codes, second_factors. Quem vai
// mudar users começa pelo UPDATE; travar com FOR SHARE e atualizar depois prende duas transações uma na outra.
package session

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"flowbank/pkg/platform/db"
)

// Session é a sessão de quem fez a requisição.
type Session struct {
	UserID       uuid.UUID
	Audience     string     // "app" ou "admin"
	Stage        string     // "password", à espera do segundo fator, ou "full"
	StrongAuthAt *time.Time // último código do aplicativo aceito nesta sessão; o de recuperação não conta
	TokenHash    [32]byte
}

// ErrStale: as credenciais mudaram desde que foram lidas, ou a sessão já foi encerrada ou venceu. Quem chama desfaz
// a transação e recusa: no login, como credencial inválida; dentro de uma sessão, como unauthenticated.
var ErrStale = errors.New("session: credencial ou sessão não vale mais")

// Create grava uma sessão nova e devolve o token do cookie. browserEpoch é o users.browser_epoch lido junto com o
// hash da senha: se ele mudou, ou se o administrador foi removido, nada é gravado e o erro é ErrStale.
func Create(ctx context.Context, tx pgx.Tx, userID uuid.UUID, browserEpoch int32, audience, stage string, strong bool) (token string, err error) {
	token, hash := newToken()
	tag, err := tx.Exec(ctx, `
		INSERT INTO sessions (token_hash, user_id, audience, stage, strong_auth_at, expires_at)
		SELECT $3, id, $4, $5, CASE WHEN $6 THEN clock_timestamp() END,
		       clock_timestamp() + CASE $4 WHEN 'admin' THEN interval '8 hours' ELSE interval '12 hours' END
		  FROM users WHERE id = $1 AND browser_epoch = $2 AND disabled_at IS NULL FOR SHARE`,
		userID, browserEpoch, hash[:], audience, stage, strong)
	return changed(token, tag.RowsAffected(), err)
}

// Rotate troca o token da sessão, e o anterior deixa de valer. strong registra um código do aplicativo aceito agora;
// sem ele, fica o registro que havia. O prazo total continua o da entrada. Na mesma transação, RevokeOthers vem antes.
func Rotate(ctx context.Context, tx pgx.Tx, s Session, stage string, strong bool) (token string, err error) {
	if _, err := tx.Exec(ctx, "SELECT FROM users WHERE id = $1 FOR SHARE", s.UserID); err != nil {
		return "", err
	}
	token, hash := newToken()
	tag, err := tx.Exec(ctx, `
		UPDATE sessions SET token_hash = $2, stage = $3, last_seen_at = clock_timestamp(),
		       strong_auth_at = CASE WHEN $4 THEN clock_timestamp() ELSE strong_auth_at END
		 WHERE token_hash = $1`, s.TokenHash[:], hash[:], stage, strong)
	return changed(token, tag.RowsAffected(), err)
}

// Revoke encerra a sessão. Se o token já não existe, devolve ErrStale: ou ela acabou, ou um Rotate simultâneo trocou o
// token e ela continua. Quem trata a saída confere a sessão de novo e só confirma a saída se ela não existir mais.
// Procurar este mesmo token não serve, porque ele não existe nos dois casos: responda 401 sem apagar o cookie, e a
// conferência é o próximo pedido do navegador, já com o cookie que estiver valendo.
func Revoke(ctx context.Context, tx pgx.Tx, s Session) error {
	tag, err := tx.Exec(ctx, "DELETE FROM sessions WHERE token_hash = $1", s.TokenHash[:])
	_, err = changed("", tag.RowsAffected(), err)
	return err
}

// RevokeOthers encerra as outras sessões da pessoa e soma 1 a users.browser_epoch, o que invalida os cookies de
// navegador conhecido. Se a própria sessão já foi encerrada, devolve ErrStale.
func RevokeOthers(ctx context.Context, tx pgx.Tx, s Session) error {
	if _, err := tx.Exec(ctx, "UPDATE users SET browser_epoch = browser_epoch + 1 WHERE id = $1", s.UserID); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, "SELECT FROM sessions WHERE token_hash = $1 FOR UPDATE", s.TokenHash[:])
	if _, err := changed("", tag.RowsAffected(), err); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "DELETE FROM sessions WHERE user_id = $1 AND token_hash <> $2", s.UserID, s.TokenHash[:])
	return err
}

// Authenticate procura a sessão do token e renova o prazo de inatividade. Vencida, encerrada ou de outro público,
// devolve ErrStale. Exatamente no limite, ainda vale.
func Authenticate(ctx context.Context, p *pgxpool.Pool, audience, token string) (Session, error) {
	s := Session{Audience: audience, TokenHash: sha256.Sum256([]byte(token))}
	err := db.InTx(ctx, p, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			UPDATE sessions SET last_seen_at = clock_timestamp()
			 WHERE token_hash = $1 AND audience = $2 AND expires_at >= clock_timestamp()
			   AND last_seen_at >= clock_timestamp() - CASE $2 WHEN 'admin' THEN interval '15 minutes' ELSE interval '30 minutes' END
			RETURNING user_id, stage, strong_auth_at`, s.TokenHash[:], audience).Scan(&s.UserID, &s.Stage, &s.StrongAuthAt)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrStale
	}
	if err != nil {
		return Session{}, err
	}
	return s, nil
}

func newToken() (token string, hash [32]byte) {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw) // nunca falha: sem aleatoriedade, o Go encerra o processo
	token = base64.RawURLEncoding.EncodeToString(raw)
	return token, sha256.Sum256([]byte(token))
}

func changed(token string, rows int64, err error) (string, error) {
	switch {
	case err != nil:
		return "", err
	case rows == 0:
		return "", ErrStale
	}
	return token, nil
}

type contextKey struct{}

// NewContext guarda a sessão conferida. Só o middleware de web a usa.
func NewContext(ctx context.Context, s Session) context.Context {
	return context.WithValue(ctx, contextKey{}, s)
}

// From devolve a sessão da requisição. Nas rotas públicas não há.
func From(ctx context.Context) (Session, bool) {
	s, ok := ctx.Value(contextKey{}).(Session)
	return s, ok
}

// CookieName é flowbank_app ou flowbank_admin.
func CookieName(audience string) string { return "flowbank_" + audience }

// Cookie monta o cookie da sessão, para web.AddCookie. Com token vazio, manda o navegador apagá-lo.
func Cookie(audience, token string) *http.Cookie {
	c := &http.Cookie{Name: CookieName(audience), Value: token, Path: "/", //nolint:gosec // Secure vem da configuração
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: SecureCookies()}
	if token == "" {
		c.MaxAge = -1
	}
	return c
}

// SecureCookies diz se os cookies saem com Secure. Só COOKIE_SECURE=false o desliga, no Compose local.
func SecureCookies() bool { return os.Getenv("COOKIE_SECURE") != "false" }
