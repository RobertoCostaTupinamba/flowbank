package identity

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"flowbank/core/internal/identity/attempts"
	"flowbank/core/internal/identity/credential"
	"flowbank/core/internal/session"
	"flowbank/core/internal/web"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/platform/secrets"
	"flowbank/pkg/platform/telemetry"
)

var (
	errInvalidCredentials = web.Problem{Status: http.StatusUnauthorized, Code: "invalid_credentials", Title: "E-mail ou senha incorretos."}
	errEmailTaken         = web.Problem{Status: http.StatusConflict, Code: "email_taken",
		Title: "Este e-mail já tem conta. Se você acabou de se cadastrar, entre com ela."}

	badEmail  = web.Field{Name: "email", Message: "Digite um e-mail válido, como nome@exemplo.com."}
	noAccount = account{} // ninguém tem este e-mail neste público
)

// accounts é o que cliente e administrador têm em comum. audience é "app" ou "admin", o público do processo.
type accounts struct {
	pool       *pgxpool.Pool
	audience   string
	browserKey []byte
}

func newAccounts(pool *pgxpool.Pool, audience string) (accounts, error) {
	name := "browser_key_" + audience
	key, err := secrets.Read(name)
	if err == nil && len(key) != 32 {
		err = fmt.Errorf("segredo %q: %d bytes em vez de 32", name, len(key))
	}
	return accounts{pool, audience, key}, err
}

// account é o que se lê antes de conferir uma senha, tudo na mesma consulta. epoch é o users.browser_epoch: o que
// nasce desta leitura só é gravado se ele ainda for o mesmo. Ligar, trocar ou desligar o segundo fator também o muda.
type account struct {
	id           uuid.UUID
	email, hash  string
	epoch        int32
	secondFactor bool
}

// O core_admin só lê a senha de um administrador ativo, e pela função. Para um administrador, o segundo fator é
// obrigatório: sem ele cadastrado, a sessão não passa de incompleta.
const (
	customerSQL = `SELECT u.id, u.email, u.password_hash, u.browser_epoch,
		EXISTS (SELECT FROM second_factors f WHERE f.user_id = u.id AND f.confirmed_at IS NOT NULL)
		FROM users u WHERE u.role = 'customer' AND `
	adminSQL = `SELECT u.id, u.email, c.password_hash, u.browser_epoch, true
		FROM users u CROSS JOIN LATERAL admin_credentials(u.email) c WHERE c.id = u.id AND `
)

// find devolve noAccount se não achar. where usa $1.
func (a accounts) find(ctx context.Context, where string, arg any) (account, error) {
	sql := customerSQL
	if a.audience == "admin" {
		sql = adminSQL
	}
	var acc account
	err := a.pool.QueryRow(ctx, sql+where, arg).Scan(&acc.id, &acc.email, &acc.hash, &acc.epoch, &acc.secondFactor)
	if errors.Is(err, pgx.ErrNoRows) {
		return noAccount, nil
	}
	return acc, err
}

// attempt é uma senha certa, com a vaga de cálculo ainda presa: solte-a no fim. A tentativa continua contada até discount.
type attempt struct {
	*credential.Slot
	a       accounts
	counted []counter
}

type counter struct {
	rule   attempts.Rule
	who    string
	window time.Time
}

// checkPassword segue "Como uma tentativa é contada", de docs/architecture/seguranca.md: lê os contadores, espera a
// vaga, soma e só então confere. No limite, é o 429; errada, errInvalidCredentials, com o evento. email é o digitado,
// que pode não ser de ninguém: a conferência custa o mesmo.
func (a accounts) checkPassword(ctx context.Context, acc account, email, password string, rules ...attempts.Rule) (_ *attempt, err error) {
	ip := web.ClientIP(ctx)
	counted := make([]counter, len(rules))
	for i, rule := range rules {
		counted[i] = counter{rule: rule, who: ip}
		if rule == attempts.LoginByIPAndEmail {
			counted[i].who += " " + email
		}
		if err := attempts.Check(ctx, a.pool, a.audience, rule, counted[i].who); err != nil {
			return nil, err
		}
	}
	slot, err := credential.AcquireSlot(ctx)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			slot.Release()
		}
	}()
	if err := db.InTx(ctx, a.pool, func(tx pgx.Tx) (err error) {
		for i, c := range counted {
			if counted[i].window, err = attempts.Count(ctx, tx, a.audience, c.rule, c.who); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	ok, err := slot.Verify(acc.hash, password)
	if err != nil && acc != noAccount {
		return nil, err
	}
	if !ok || acc == noAccount {
		return nil, a.refuse(ctx, acc.id)
	}
	return &attempt{slot, a, counted}, nil
}

// refuse registra a falha e devolve errInvalidCredentials.
func (a accounts) refuse(ctx context.Context, who uuid.UUID) error {
	subject := &who
	if who == uuid.Nil {
		subject = nil
	}
	if err := db.InTx(ctx, a.pool, func(tx pgx.Tx) error { return record(ctx, tx, "login_failed", nil, subject) }); err != nil {
		return err
	}
	return errInvalidCredentials
}

// discount tira a tentativa dos contadores. O que ela permitiu já está decidido: se falhar, sobra uma falha contada.
func (t *attempt) discount(ctx context.Context) {
	for _, c := range t.counted {
		if err := attempts.Discount(ctx, t.a.pool, t.a.audience, c.rule, c.who, c.window); err != nil {
			slog.WarnContext(ctx, "uma tentativa certa continua contada", "error", telemetry.SafeText(err))
		}
	}
}

// entry é a sessão que open, em enter, criou ou cujo token trocou.
type entry struct {
	userID uuid.UUID
	epoch  int32  // o users.browser_epoch lido com a senha, ou sob a trava de users
	stage  string // "password" ou "full"
	token  string
	event  string // o que registrar se a sessão ficou completa
}

// enter termina um login, e tudo mais que entregue uma sessão completa. Em uma transação, executa open e registra o
// evento. Depois do COMMIT, entrega o cookie da sessão e, só se ela estiver completa, o de navegador conhecido. Um erro
// de open, como session.ErrStale, volta como veio, e então nada foi gravado e nenhum cookie sai.
//
// open pode rodar mais de uma vez: não deve ter efeito fora de tx.
func (a accounts) enter(ctx context.Context, open func(tx pgx.Tx) (entry, error)) error {
	var e entry
	err := db.InTx(ctx, a.pool, func(tx pgx.Tx) (err error) {
		if e, err = open(tx); err != nil || e.stage != "full" {
			return err
		}
		return record(ctx, tx, e.event, &e.userID, &e.userID)
	})
	if err != nil {
		return err
	}
	web.AddCookie(ctx, session.Cookie(a.audience, e.token))
	if e.stage == "full" {
		web.AddCookie(ctx, a.browserCookie(e.userID, e.epoch))
	}
	return nil
}

// login devolve o estágio da sessão que abriu. Com segundo fator, ela só aceita o código e a saída.
func (a accounts) login(ctx context.Context, typed, password string, browser *string) (stage string, err error) {
	email, ok := credential.NormalizeEmail(typed)
	var wrong []web.Field
	if !ok {
		wrong = append(wrong, badEmail)
	}
	if password == "" {
		wrong = append(wrong, web.Field{Name: "password", Message: "Digite a senha."})
	}
	if wrong != nil {
		return "", web.Invalid(wrong...)
	}
	acc, err := a.find(ctx, "u.email = $1", email)
	if err != nil {
		return "", err
	}
	rules := []attempts.Rule{attempts.LoginByIPAndEmail, attempts.LoginByIP}
	if browser != nil && a.knownBrowser(*browser, acc, time.Now()) {
		rules = rules[:1]
	}
	try, err := a.checkPassword(ctx, acc, email, password, rules...)
	if err != nil {
		return "", err
	}
	defer try.Release() // só depois do desconto: assim, no máximo 4 tentativas certas estão contadas ao mesmo tempo
	stage = "full"
	if acc.secondFactor {
		stage = "password"
	}
	err = a.enter(ctx, func(tx pgx.Tx) (entry, error) {
		token, err := session.Create(ctx, tx, acc.id, acc.epoch, a.audience, stage, false)
		return entry{acc.id, acc.epoch, stage, token, "login_succeeded"}, err
	})
	if errors.Is(err, session.ErrStale) { // a credencial mudou durante a conferência
		return "", a.refuse(ctx, acc.id)
	}
	if err != nil {
		return "", err
	}
	try.discount(ctx)
	return stage, nil
}

// logout só apaga o cookie se foi este pedido que encerrou a sessão.
func (a accounts) logout(ctx context.Context) error {
	s, _ := session.From(ctx)
	if err := db.InTx(ctx, a.pool, func(tx pgx.Tx) error {
		if err := session.Revoke(ctx, tx, s); err != nil {
			return err
		}
		return record(ctx, tx, "logout", &s.UserID, &s.UserID)
	}); err != nil {
		return err
	}
	web.AddCookie(ctx, session.Cookie(a.audience, ""))
	return nil
}

func (a accounts) changePassword(ctx context.Context, current, next string) error {
	s, _ := session.From(ctx)
	acc, err := a.find(ctx, "u.id = $1", s.UserID)
	if err != nil {
		return err
	}
	if acc == noAccount { // o administrador acabou de ser removido
		return session.ErrStale
	}
	var wrong []web.Field
	if current == "" {
		wrong = append(wrong, web.Field{Name: "current_password", Message: "Digite a senha atual."})
	}
	if err := credential.CheckPassword(acc.email, next); err != nil {
		wrong = append(wrong, web.Field{Name: "new_password", Message: "A senha " + err.Error() + "."})
	}
	if wrong != nil {
		return web.Invalid(wrong...)
	}
	try, err := a.checkPassword(ctx, acc, acc.email, current, attempts.LoginByIPAndEmail)
	if err != nil {
		return err
	}
	defer try.Release()
	try.discount(ctx)
	hash, err := try.Hash(next)
	if err != nil {
		return err
	}
	return a.enter(ctx, func(tx pgx.Tx) (entry, error) {
		e := entry{userID: s.UserID, stage: "full", event: "password_changed"}
		// O UPDATE vem primeiro: trava users, e daqui em diante o segundo fator e o contador não mudam.
		if _, err := tx.Exec(ctx, "UPDATE users SET password_hash = $2 WHERE id = $1", s.UserID, hash); err != nil {
			return e, err
		}
		recent, err := session.RecentCode(ctx, tx, s)
		if err != nil {
			return e, err
		}
		required := a.audience == "admin"
		if !required {
			if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM second_factors WHERE user_id = $1 AND confirmed_at IS NOT NULL)", s.UserID).Scan(&required); err != nil {
				return e, err
			}
		}
		if required && !recent {
			return e, web.ErrStepUpRequired
		}
		if e.epoch, err = revokeOthers(ctx, tx, s); err != nil {
			return e, err
		}
		e.token, err = session.Rotate(ctx, tx, s, "full", false)
		return e, err
	})
}

// revokeOthers encerra as outras sessões e devolve o contador novo, que vai no cookie de navegador conhecido.
func revokeOthers(ctx context.Context, tx pgx.Tx, s session.Session) (epoch int32, err error) {
	if err := session.RevokeOthers(ctx, tx, s); err != nil {
		return 0, err
	}
	err = tx.QueryRow(ctx, "SELECT browser_epoch FROM users WHERE id = $1", s.UserID).Scan(&epoch)
	return epoch, err
}

// record deixa o evento de segurança, sem details. actor é quem fez, nil quando não se sabe; subject, a conta atingida.
func record(ctx context.Context, tx pgx.Tx, action string, actor, subject *uuid.UUID) error {
	_, err := tx.Exec(ctx, "SELECT record_security_event($1, $2, $3, '{}', $4)", action, actor, subject, telemetry.TraceID(ctx))
	return err
}

// violates diz se err é a recusa da restrição name.
func violates(err error, name string) bool {
	pg, ok := errors.AsType[*pgconn.PgError](err)
	return ok && pg.ConstraintName == name
}
