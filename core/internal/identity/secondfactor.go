package identity

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"flowbank/core/internal/appapi"
	"flowbank/core/internal/identity/attempts"
	"flowbank/core/internal/identity/credential"
	"flowbank/core/internal/session"
	"flowbank/core/internal/web"
	"flowbank/pkg/platform/db"
	"flowbank/pkg/platform/totp"
)

var (
	errInvalidCode = web.Problem{Status: http.StatusUnauthorized, Code: "invalid_code",
		Title: "Código inválido ou já usado. Espere o próximo código do aplicativo e tente de novo."}

	// errWrongCode, dentro de uma transação, a desfaz. Quem usa withCode responde errInvalidCode.
	errWrongCode = errors.New("identity: código recusado")

	codeFormat = regexp.MustCompile(`^([0-9]{6}|[A-Z2-7]{16})$`)
)

// readCode aceita o código como a pessoa o digitou ou colou, sem diferença de maiúsculas, espaços e hífens.
func readCode(typed string) (code string, wrong []web.Field) {
	code = strings.ToUpper(strings.Map(func(r rune) rune {
		if r == '-' || unicode.IsSpace(r) {
			return -1
		}
		return r
	}, typed))
	if !codeFormat.MatchString(code) {
		wrong = append(wrong, web.Field{Name: "code", Message: "Digite os 6 números do aplicativo ou um código de recuperação de 16 caracteres."})
	}
	return code, wrong
}

// withCode conta a tentativa e só então chama use, que confere o código em uma transação e, se ele não servir, devolve
// errWrongCode. A tentativa certa é descontada, e também a de uma sessão que acabou no meio: nada foi conferido.
func (a accounts) withCode(ctx context.Context, who uuid.UUID, use func() error) error {
	window, err := attempts.Count(ctx, a.pool, a.audience, attempts.SecondFactor, who.String())
	if err != nil {
		return err
	}
	err = use()
	if errors.Is(err, errWrongCode) {
		if err := db.InTx(ctx, a.pool, func(tx pgx.Tx) error {
			return record(ctx, tx, "second_factor_failed", noDetails, &who, &who)
		}); err != nil {
			return err
		}
		return errInvalidCode
	}
	if err == nil || errors.Is(err, session.ErrStale) {
		(&attempt{a: a, counted: []counter{{attempts.SecondFactor, who.String(), window}}}).discount(ctx)
	}
	return err
}

// spendApp gasta em tx um código do aplicativo que vale hoje.
func (a accounts) spendApp(ctx context.Context, tx pgx.Tx, who uuid.UUID, code string) error {
	var sealed []byte
	var last int64
	err := tx.QueryRow(ctx, "SELECT secret_ciphertext, last_used_step FROM second_factors WHERE user_id = $1 AND confirmed_at IS NOT NULL FOR UPDATE",
		who).Scan(&sealed, &last)
	if errors.Is(err, pgx.ErrNoRows) {
		return errWrongCode
	}
	if err != nil {
		return err
	}
	secret, err := credential.OpenTOTP(a.mfaKey, who, sealed)
	if err != nil {
		return err
	}
	step, ok := totp.Match(secret, code, time.Now(), last) // a hora depois da espera pela trava
	if !ok {
		return errWrongCode
	}
	_, err = tx.Exec(ctx, "UPDATE second_factors SET last_used_step = $2 WHERE user_id = $1", who, step)
	return err
}

// fromApp separa os dois tipos: só o código do aplicativo conta como recente.
func fromApp(code string) bool { return len(code) == 6 }

// spend gasta em tx um código do aplicativo ou de recuperação.
func (a accounts) spend(ctx context.Context, tx pgx.Tx, who uuid.UUID, code string) error {
	if fromApp(code) {
		return a.spendApp(ctx, tx, who, code)
	}
	hash := sha256.Sum256([]byte(code))
	tag, err := tx.Exec(ctx, "UPDATE recovery_codes SET used_at = now() WHERE user_id = $1 AND code_hash = $2 AND used_at IS NULL", who, hash[:])
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errWrongCode
	}
	return record(ctx, tx, "recovery_code_used", noDetails, &who, &who)
}

// submitSecondFactor completa o login.
func (a accounts) submitSecondFactor(ctx context.Context, typed string) error {
	s, _ := session.From(ctx)
	code, wrong := readCode(typed)
	if wrong != nil {
		return web.Invalid(wrong...)
	}
	if s.Stage == "full" { // já entrou: gastar um código, talvez de recuperação, não serviria para nada
		return errInvalidCode
	}
	return a.withCode(ctx, s.UserID, func() error {
		return a.enter(ctx, func(tx pgx.Tx) (entry, error) {
			e := entry{userID: s.UserID, stage: "full", event: "login_succeeded"}
			// Rotate vem primeiro: trava users e a sessão, na ordem do pacote session, e recusa a que já acabou.
			var err error
			if e.token, err = session.Rotate(ctx, tx, s, e.stage, fromApp(code)); err != nil {
				return e, err
			}
			if err := tx.QueryRow(ctx, "SELECT browser_epoch FROM users WHERE id = $1", s.UserID).Scan(&e.epoch); err != nil {
				return e, err
			}
			return e, a.spend(ctx, tx, s.UserID, code)
		})
	})
}

// stepUp confirma a identidade de novo, só com o código do aplicativo.
func (a accounts) stepUp(ctx context.Context, typed string) error {
	s, _ := session.From(ctx)
	code, wrong := readCode(typed)
	if wrong != nil {
		return web.Invalid(wrong...)
	}
	var token string
	if err := a.withCode(ctx, s.UserID, func() error {
		return db.InTx(ctx, a.pool, func(tx pgx.Tx) (err error) {
			if token, err = session.Rotate(ctx, tx, s, "full", true); err != nil {
				return err
			}
			return a.spendApp(ctx, tx, s.UserID, code)
		})
	}); err != nil {
		return err
	}
	web.AddCookie(ctx, session.Cookie(a.audience, token))
	return nil
}

// startSecondFactor gera um segredo que só passa a valer com confirmSecondFactor. Com o segundo fator já ligado, gasta
// aqui o código que autoriza a troca. A sessão não muda.
func (a accounts) startSecondFactor(ctx context.Context, password string, typed *string) (setup appapi.SecondFactorSetup, err error) {
	s, _ := session.From(ctx)
	acc, err := a.find(ctx, "u.id = $1", s.UserID)
	if err != nil {
		return setup, err
	}
	var wrong []web.Field
	if password == "" {
		wrong = append(wrong, web.Field{Name: "password", Message: "Digite a senha."})
	}
	var code string
	if typed == nil {
		typed = new(string)
	}
	if acc.secondFactor || *typed != "" {
		var bad []web.Field
		code, bad = readCode(*typed)
		wrong = append(wrong, bad...)
	}
	if wrong != nil {
		return setup, web.Invalid(wrong...)
	}
	try, err := a.checkPassword(ctx, &s.UserID, acc, acc.email, password, attempts.LoginByIPAndEmail)
	if err != nil {
		return setup, err
	}
	try.discount(ctx)
	try.Release()

	secret, text, uri := credential.NewTOTP(acc.email)
	setup = appapi.SecondFactorSetup{Secret: text, OtpauthUri: uri}
	sealed, err := credential.SealTOTP(a.mfaKey, s.UserID, secret)
	if err != nil {
		return setup, err
	}
	save := func() error {
		return db.InTx(ctx, a.pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "SELECT FROM users WHERE id = $1 FOR SHARE", s.UserID); err != nil {
				return err
			}
			if _, err := session.RecentCode(ctx, tx, s); err != nil { // só para travar a sessão e saber que ela ainda vale
				return err
			}
			if acc.secondFactor {
				if err := a.spend(ctx, tx, s.UserID, code); err != nil {
					return err
				}
			}
			// now() é o mesmo do used_at de um código de recuperação gasto acima: é assim que confirm sabe o que autorizou.
			return tx.QueryRow(ctx, `
				INSERT INTO second_factors (user_id, pending_ciphertext, pending_expires_at) VALUES ($1, $2, now() + interval '10 minutes')
				ON CONFLICT (user_id) DO UPDATE SET pending_ciphertext = excluded.pending_ciphertext, pending_expires_at = excluded.pending_expires_at
				RETURNING pending_expires_at`, s.UserID, sealed).Scan(&setup.ExpiresAt)
		})
	}
	if acc.secondFactor {
		err = a.withCode(ctx, s.UserID, save)
	} else {
		err = save()
	}
	setup.ExpiresAt = setup.ExpiresAt.UTC()
	return setup, err
}

// confirmSecondFactor põe em uso o segredo pedido por último e devolve os códigos de recuperação novos.
func (a accounts) confirmSecondFactor(ctx context.Context, typed string) (codes [10]string, err error) {
	s, _ := session.From(ctx)
	code, wrong := readCode(typed)
	if wrong != nil {
		return codes, web.Invalid(wrong...)
	}
	codes, hashes, err := credential.NewRecoveryCodes()
	if err != nil {
		return codes, err
	}
	return codes, a.withCode(ctx, s.UserID, func() error {
		return a.enter(ctx, func(tx pgx.Tx) (entry, error) {
			e := entry{userID: s.UserID, stage: "full", event: "second_factor_enabled"}
			var err error
			if e.epoch, err = revokeOthers(ctx, tx, s); err != nil { // trava users: daqui em diante só esta transação mexe na credencial
				return e, err
			}
			if e.token, err = session.Rotate(ctx, tx, s, e.stage, true); err != nil {
				return e, err
			}
			var sealed []byte
			var replaces, byRecovery bool
			err = tx.QueryRow(ctx, `
				SELECT pending_ciphertext, confirmed_at IS NOT NULL,
				       EXISTS (SELECT FROM recovery_codes r WHERE r.user_id = f.user_id AND r.used_at = f.pending_expires_at - interval '10 minutes')
				  FROM second_factors f WHERE user_id = $1 AND pending_expires_at >= clock_timestamp()`, s.UserID).Scan(&sealed, &replaces, &byRecovery)
			if errors.Is(err, pgx.ErrNoRows) {
				return e, errWrongCode
			}
			if err != nil {
				return e, err
			}
			if replaces {
				e.event, e.details = "second_factor_replaced", `{"method": "app_code"}`
				if byRecovery {
					e.details = `{"method": "recovery_code"}`
				}
			}
			secret, err := credential.OpenTOTP(a.mfaKey, s.UserID, sealed)
			if err != nil {
				return e, err
			}
			step, ok := totp.Match(secret, code, time.Now(), 0) // o último usado era do aparelho antigo
			if !ok {
				return e, errWrongCode
			}
			if _, err := tx.Exec(ctx, "DELETE FROM recovery_codes WHERE user_id = $1", s.UserID); err != nil {
				return e, err
			}
			if _, err := tx.Exec(ctx, "INSERT INTO recovery_codes (user_id, code_hash) SELECT $1, unnest($2::bytea[])", s.UserID, hashes[:]); err != nil {
				return e, err
			}
			_, err = tx.Exec(ctx, `UPDATE second_factors SET secret_ciphertext = pending_ciphertext, confirmed_at = clock_timestamp(), last_used_step = $2,
				pending_ciphertext = NULL, pending_expires_at = NULL WHERE user_id = $1`, s.UserID, step)
			return e, err
		})
	})
}

func (a accounts) removeSecondFactor(ctx context.Context) error {
	s, _ := session.From(ctx)
	return a.enter(ctx, func(tx pgx.Tx) (entry, error) {
		e := entry{userID: s.UserID, stage: "full", event: "second_factor_disabled"}
		var err error
		if e.epoch, err = revokeOthers(ctx, tx, s); err != nil {
			return e, err
		}
		on, err := hasSecondFactor(ctx, tx, s.UserID)
		if err != nil {
			return e, err
		}
		if !on {
			return e, web.ErrNotFound
		}
		recent, err := session.RecentCode(ctx, tx, s)
		if err != nil {
			return e, err
		}
		if !recent {
			return e, web.ErrStepUpRequired
		}
		if e.token, err = session.Rotate(ctx, tx, s, e.stage, false); err != nil {
			return e, err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM recovery_codes WHERE user_id = $1", s.UserID); err != nil {
			return e, err
		}
		_, err = tx.Exec(ctx, "DELETE FROM second_factors WHERE user_id = $1", s.UserID)
		return e, err
	})
}

func hasSecondFactor(ctx context.Context, tx pgx.Tx, who uuid.UUID) (on bool, err error) {
	err = tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM second_factors WHERE user_id = $1 AND confirmed_at IS NOT NULL)", who).Scan(&on)
	return on, err
}
