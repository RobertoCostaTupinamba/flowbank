package identity

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"flowbank/core/internal/appapi"
	"flowbank/core/internal/identity/attempts"
	"flowbank/core/internal/identity/credential"
	"flowbank/core/internal/session"
	"flowbank/core/internal/web"
	"flowbank/pkg/platform/db"
)

// O total do dia a partir do qual uma transferência pede código, e o teto de quem não tem segundo fator há 24 horas.
const stepUpAboveCents = 100_000

func (a accounts) register(ctx context.Context, in appapi.RegisterInput) (me appapi.Me, err error) {
	if _, err := attempts.Count(ctx, a.pool, a.audience, attempts.Registration, web.ClientIP(ctx)); err != nil {
		return me, err
	}
	var wrong []web.Field
	email, ok := credential.NormalizeEmail(in.Email)
	if !ok {
		wrong = append(wrong, badEmail)
	}
	name, problem := web.Text(in.DisplayName, 1, 80)
	if problem != "" {
		wrong = append(wrong, web.Field{Name: "display_name", Message: problem})
	}
	if err := credential.CheckPassword(email, in.Password); err != nil {
		wrong = append(wrong, web.Field{Name: "password", Message: "A senha " + err.Error() + "."})
	}
	if wrong != nil {
		return me, web.Invalid(wrong...)
	}
	slot, err := credential.AcquireSlot(ctx)
	if err != nil {
		return me, err
	}
	hash, err := slot.Hash(in.Password)
	slot.Release()
	if err != nil {
		return me, err
	}
	err = a.enter(ctx, func(tx pgx.Tx) (entry, error) {
		e := entry{stage: "full", event: "signed_up"}
		if err := tx.QueryRow(ctx, "INSERT INTO users (email, display_name, password_hash) VALUES ($1, $2, $3) RETURNING id, browser_epoch",
			email, name, hash).Scan(&e.userID, &e.epoch); err != nil {
			return e, err
		}
		var err error
		if e.token, err = session.Create(ctx, tx, e.userID, e.epoch, a.audience, e.stage, false); err != nil {
			return e, err
		}
		me, err = loadMe(ctx, tx, e.userID)
		return e, err
	})
	switch {
	case violates(err, "users_email_key"):
		return me, errEmailTaken
	case violates(err, "users_email_check"): // uma letra que o banco passa para minúscula de outro jeito
		return me, web.Invalid(badEmail)
	}
	return me, err
}

func (a accounts) logoutOthers(ctx context.Context) error {
	s, _ := session.From(ctx)
	var epoch int32
	if err := db.InTx(ctx, a.pool, func(tx pgx.Tx) (err error) {
		epoch, err = revokeOthers(ctx, tx, s)
		return err
	}); err != nil {
		return err
	}
	web.AddCookie(ctx, a.browserCookie(s.UserID, epoch))
	return nil
}

func loadMe(ctx context.Context, q attempts.Querier, id uuid.UUID) (appapi.Me, error) {
	me := appapi.Me{Id: id, StepUpAboveCents: stepUpAboveCents}
	var confirmed *time.Time
	err := q.QueryRow(ctx, `
		SELECT u.email, u.display_name, u.daily_limit_cents, f.confirmed_at,
		       (SELECT count(*) FROM recovery_codes r WHERE r.user_id = u.id AND r.used_at IS NULL),
		       coalesce((SELECT used_cents FROM daily_usage d WHERE d.user_id = u.id AND d.kind = 'transfer'
		                 AND d.day = (now() AT TIME ZONE 'America/Sao_Paulo')::date), 0)
		  FROM users u LEFT JOIN second_factors f ON f.user_id = u.id WHERE u.id = $1`, id).
		Scan(&me.Email, &me.DisplayName, &me.DailyLimitCents, &confirmed, &me.RecoveryCodesLeft, &me.DailyUsedCents)
	if confirmed != nil {
		me.SecondFactorEnabled = true
		me.SecondFactorTrustedAt = new(confirmed.UTC().Add(24 * time.Hour))
	}
	return me, err
}
