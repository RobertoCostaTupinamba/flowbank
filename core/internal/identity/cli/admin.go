// Package cli cria, recupera e remove administradores pelo terminal do servidor. Não existe outro caminho: pela web,
// ninguém cria, promove nem devolve o acesso a um administrador. O pool é o de core_owner.
//
// Os erros são frases para quem digitou e não levam e-mail, senha, código nem segredo.
package cli

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base32"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/term"
	"rsc.io/qr"

	"flowbank/core/internal/identity/credential"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/platform/secrets"
	"flowbank/pkg/platform/telemetry"
	"flowbank/pkg/platform/totp"
)

var (
	errTaken   = errors.New("esse e-mail já tem conta")
	errNoAdmin = errors.New("não há administrador ativo com esse e-mail")
	errClosed  = errors.New("a digitação foi encerrada antes do fim; nada foi gravado")
)

// CreateAdmin pede e-mail, nome e senha, mostra o segundo fator e os códigos de recuperação e só grava a conta depois
// de um código correto.
func CreateAdmin(ctx context.Context, in io.Reader, out io.Writer, pool *pgxpool.Pool) error {
	key, err := secrets.Read("mfa_key") // antes de perguntar: sem ela, tudo que se digitasse seria perdido
	if err != nil {
		return err
	}
	t := newTerminal(in, out)
	email, err := t.askEmail()
	if err != nil {
		return err
	}
	var taken bool
	if err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT FROM users WHERE email = $1)", email).Scan(&taken); err != nil {
		return notRead(err)
	}
	if taken {
		return errTaken
	}
	name, err := t.ask("Nome: ")
	if err != nil {
		return err
	}
	if n := utf8.RuneCountInString(name); n < 1 || n > 80 || !printable(name) {
		return errors.New("o nome precisa ter de 1 a 80 caracteres, sem caracteres de controle")
	}
	password, err := t.askPassword("Senha: ")
	if err != nil {
		return err
	}
	if err := credential.CheckPassword(email, password); err != nil {
		return fmt.Errorf("a senha %w", err)
	}
	again, err := t.askPassword("Senha, de novo: ")
	if err != nil {
		return err
	}
	if again != password {
		return errors.New("as duas senhas não são iguais")
	}
	passwordHash, err := hash(ctx, password)
	if err != nil {
		return err
	}
	f, err := t.enroll(email, key)
	if err != nil {
		return err
	}
	traceID := telemetry.TraceID(ctx)
	err = db.InTx(ctx, pool, func(tx pgx.Tx) error {
		var id uuid.UUID
		if err := tx.QueryRow(ctx, "INSERT INTO users (role, email, display_name, password_hash) VALUES ('admin', $1, $2, $3) RETURNING id",
			email, name, passwordHash).Scan(&id); err != nil {
			return err
		}
		return f.save(ctx, tx, id, "admin_created", traceID)
	})
	if pg, ok := errors.AsType[*pgconn.PgError](err); ok && pg.ConstraintName == "users_email_key" {
		return errTaken
	}
	if err != nil {
		return failed(err)
	}
	return t.say("\nAdministrador criado.\n")
}

// ResetAdmin troca o segundo fator e os códigos de recuperação de quem perdeu o aparelho, encerra as sessões e faz os
// navegadores conhecidos deixarem de valer. A senha continua a mesma.
func ResetAdmin(ctx context.Context, in io.Reader, out io.Writer, pool *pgxpool.Pool) error {
	key, err := secrets.Read("mfa_key")
	if err != nil {
		return err
	}
	t := newTerminal(in, out)
	email, id, err := t.askAdmin(ctx, pool)
	if err != nil {
		return err
	}
	f, err := t.enroll(email, key)
	if err != nil {
		return err
	}
	traceID := telemetry.TraceID(ctx)
	err = db.InTx(ctx, pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE users SET browser_epoch = browser_epoch + 1 WHERE id = $1 AND role = 'admin' AND disabled_at IS NULL", id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 { // removido enquanto o código era digitado
			return errNoAdmin
		}
		if _, err := tx.Exec(ctx, "DELETE FROM sessions WHERE user_id = $1", id); err != nil {
			return err
		}
		return f.save(ctx, tx, id, "admin_reset", traceID)
	})
	if err != nil {
		return failed(err)
	}
	return t.say("\nSegundo fator trocado. As sessões foram encerradas.\n")
}

// RemoveAdmin desativa a conta. A função do banco apaga credenciais e sessões, cancela os pedidos em aberto e deixa o
// evento de segurança.
func RemoveAdmin(ctx context.Context, in io.Reader, out io.Writer, pool *pgxpool.Pool) error {
	t := newTerminal(in, out)
	_, id, err := t.askAdmin(ctx, pool)
	if err != nil {
		return err
	}
	err = db.InTx(ctx, pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "SELECT remove_admin($1)", id)
		return err
	})
	if pg, ok := errors.AsType[*pgconn.PgError](err); ok && pg.Code == "FB004" { // removido por outro terminal agora mesmo
		return errNoAdmin
	}
	if err != nil {
		return failed(err)
	}
	return t.say("\nAdministrador removido.\n")
}

func hash(ctx context.Context, password string) (string, error) {
	slot, err := credential.AcquireSlot(ctx)
	if err != nil {
		return "", err
	}
	defer slot.Release()
	return slot.Hash(password)
}

func notRead(err error) error {
	return fmt.Errorf("não foi possível consultar o banco; nada foi gravado: %w", err)
}

// failed explica um erro de db.InTx.
func failed(err error) error {
	switch {
	case errors.Is(err, errNoAdmin):
		return err
	case errors.Is(err, db.ErrUnavailable), errors.Is(err, context.Canceled):
		return fmt.Errorf("o banco não confirmou, e a mudança pode ter sido gravada; confira antes de repetir: %w", err)
	}
	return fmt.Errorf("o banco recusou e nada foi gravado: %w", err)
}

// factor é um segundo fator que a pessoa já provou ter no aplicativo.
type factor struct {
	key, secret []byte
	hashes      [10][]byte
	step        int64
}

// save troca o segundo fator e os códigos de id e registra o evento, na ordem de travas do pacote session.
func (f factor) save(ctx context.Context, tx pgx.Tx, id uuid.UUID, action, traceID string) error {
	sealed, err := credential.SealTOTP(f.key, id, f.secret)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM recovery_codes WHERE user_id = $1", id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO recovery_codes (user_id, code_hash) SELECT $1, unnest($2::bytea[])", id, f.hashes[:]); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO second_factors (user_id, secret_ciphertext, confirmed_at, last_used_step) VALUES ($1, $2, clock_timestamp(), $3)
		ON CONFLICT (user_id) DO UPDATE SET secret_ciphertext = excluded.secret_ciphertext, confirmed_at = excluded.confirmed_at,
		       last_used_step = excluded.last_used_step, pending_ciphertext = NULL, pending_expires_at = NULL`, id, sealed, f.step); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "SELECT record_security_event($1, NULL, $2, '{}', $3)", action, id, traceID)
	return err
}

type terminal struct {
	in    io.Reader
	lines *bufio.Reader
	out   io.Writer
}

func newTerminal(in io.Reader, out io.Writer) terminal {
	return terminal{in: in, lines: bufio.NewReader(in), out: out}
}

func (t terminal) say(text string) error {
	_, err := io.WriteString(t.out, text)
	return err
}

func (t terminal) ask(question string) (string, error) {
	answer, err := t.line(question)
	return strings.TrimSpace(answer), err
}

// line devolve o que foi digitado, inclusive espaços nas pontas, que valem em uma senha.
func (t terminal) line(question string) (string, error) {
	if err := t.say(question); err != nil {
		return "", err
	}
	answer, err := t.lines.ReadString('\n')
	if errors.Is(err, io.EOF) {
		return "", errClosed
	}
	return strings.TrimRight(answer, "\r\n"), err
}

// askPassword não mostra o que é digitado. Fora de um terminal não há o que esconder, e lê uma linha comum.
func (t terminal) askPassword(question string) (string, error) {
	file, ok := t.in.(*os.File)
	if !ok || !term.IsTerminal(int(file.Fd())) {
		return t.line(question)
	}
	if err := t.say(question); err != nil {
		return "", err
	}
	password, err := term.ReadPassword(int(file.Fd()))
	if errors.Is(err, io.EOF) {
		return "", errClosed
	}
	if err != nil {
		return "", err
	}
	return string(password), t.say("\n")
}

func (t terminal) askEmail() (string, error) {
	email, err := t.ask("E-mail: ")
	if err != nil {
		return "", err
	}
	email = strings.ToLower(email)
	name, host, _ := strings.Cut(email, "@")
	if name == "" || host == "" || strings.Contains(host, "@") || utf8.RuneCountInString(email) > 254 ||
		!printable(email) || strings.ContainsFunc(email, unicode.IsSpace) {
		return "", errors.New("o e-mail não é válido")
	}
	return email, nil
}

func (t terminal) askAdmin(ctx context.Context, pool *pgxpool.Pool) (email string, id uuid.UUID, err error) {
	if email, err = t.askEmail(); err != nil {
		return "", id, err
	}
	err = pool.QueryRow(ctx, "SELECT id FROM users WHERE email = $1 AND role = 'admin' AND disabled_at IS NULL", email).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", id, errNoAdmin
	}
	if err != nil {
		return "", id, notRead(err)
	}
	return email, id, nil
}

// enroll mostra um segundo fator novo e os códigos de recuperação, e só volta sem erro depois de um código correto.
func (t terminal) enroll(email string, key []byte) (f factor, err error) {
	f.key, f.secret = key, make([]byte, 20)
	_, _ = rand.Read(f.secret) // nunca falha desde o Go 1.24
	codes, hashes, err := credential.NewRecoveryCodes()
	if err != nil {
		return f, err
	}
	f.hashes = hashes
	typed := base32.StdEncoding.EncodeToString(f.secret)
	uri := url.URL{Scheme: "otpauth", Host: "totp", Path: "/FlowBank:" + email,
		RawQuery: url.Values{"issuer": {"FlowBank"}, "secret": {typed}}.Encode()}
	picture, err := drawQR(uri.String())
	if err != nil {
		return f, err
	}
	if err := t.say("\nLeia com o aplicativo de autenticação:\n\n" + picture + "\nOu digite esta chave: " + typed +
		"\n\nCódigos de recuperação. Guarde agora: não aparecem de novo, e cada um vale uma vez.\n\n  " +
		strings.Join(codes[:], "\n  ") + "\n\n"); err != nil {
		return f, err
	}
	for {
		code, err := t.ask("Código de 6 números do aplicativo: ")
		if err != nil {
			return f, err
		}
		var ok bool
		if f.step, ok = totp.Match(f.secret, strings.ReplaceAll(code, " ", ""), time.Now(), 0); ok {
			return f, nil
		}
		if err := t.say("Código incorreto. Confira o relógio do aparelho e tente o próximo.\n"); err != nil {
			return f, err
		}
	}
}

// drawQR põe dois quadrados em cada letra, um sobre o outro. As cores vão escritas, preto no branco, porque em um
// terminal escuro o desenho sairia invertido e muitos aplicativos não o leriam.
func drawQR(text string) (string, error) {
	code, err := qr.Encode(text, qr.L)
	if err != nil {
		return "", err
	}
	const margin = 4 // o mínimo da norma
	var b strings.Builder
	for y := -margin; y < code.Size+margin; y += 2 {
		b.WriteString("\x1b[30;107m")
		for x := -margin; x < code.Size+margin; x++ {
			switch top, bottom := code.Black(x, y), code.Black(x, y+1); {
			case top && bottom:
				b.WriteRune('█')
			case top:
				b.WriteRune('▀')
			case bottom:
				b.WriteRune('▄')
			default:
				b.WriteByte(' ')
			}
		}
		b.WriteString("\x1b[0m\n")
	}
	return b.String(), nil
}

func printable(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}
