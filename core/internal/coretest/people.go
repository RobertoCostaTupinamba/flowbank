// Package coretest cria no banco do core as pessoas e o dinheiro de que os testes precisam, sem passar pela API.
package coretest

import (
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"flowbank/core/internal/identity/credential"
	"flowbank/pkg/testkit"
)

// MFAKey é a chave que cifra os segredos de segundo fator destas pessoas, sorteada a cada execução. Entregue-a ao
// código testado; Keys a grava como mfa_key em SECRETS_DIR, e Process a entrega ao processo.
var MFAKey = random(32)

// Person é uma conta pronta, com o que só o dono dela sabe.
type Person struct {
	ID                    uuid.UUID
	Email, Name, Password string
	TOTPSecret            []byte   // nil sem segundo fator; o código sai de totp.Code ou de testkit.Clock.NextCode
	RecoveryCodes         []string // 10, nenhum usado; nil sem segundo fator
}

// Option muda a pessoa que Customer cria.
type Option func(*options)

type options struct{ secondFactor *time.Time }

// WithSecondFactor liga o segundo fator na data dada, em uma conta criada pelo menos uma hora antes. O teto de
// R$ 1.000,00 por dia vale até 24 horas depois dela.
func WithSecondFactor(confirmedAt time.Time) Option {
	return func(o *options) { o.secondFactor = &confirmedAt }
}

// Customer cria um cliente sem carteira e, sem opções, sem segundo fator.
func Customer(t *testing.T, pg *testkit.PG, opts ...Option) *Person {
	t.Helper()
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	return create(t, pg, "customer", o)
}

// Admin cria um administrador ativo, com o segundo fator ligado há dois dias.
func Admin(t *testing.T, pg *testkit.PG) *Person {
	t.Helper()
	return create(t, pg, "admin", options{secondFactor: new(time.Now().Add(-48 * time.Hour))})
}

func create(t *testing.T, pg *testkit.PG, role string, o options) *Person {
	t.Helper()
	p := &Person{Email: strings.ToLower(rand.Text()) + "@example.com", Password: rand.Text()}
	p.Name = "Pessoa " + p.Email[:4]
	slot, err := credential.AcquireSlot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer slot.Release()
	hash, err := slot.Hash(p.Password)
	if err != nil {
		t.Fatal(err)
	}
	err = pgx.BeginFunc(t.Context(), pg.Owner, func(tx pgx.Tx) error {
		err := tx.QueryRow(t.Context(), "INSERT INTO users (role, email, display_name, password_hash) VALUES ($1, $2, $3, $4) RETURNING id",
			role, p.Email, p.Name, hash).Scan(&p.ID)
		if err != nil || o.secondFactor == nil {
			return err
		}
		// Uma conta criada agora não pode ter ligado o segundo fator ontem. O id acompanha, como no produto.
		err = tx.QueryRow(t.Context(), `UPDATE users SET created_at = $2, id = uuidv7($2 - clock_timestamp())
			WHERE id = $1 AND created_at > $2 RETURNING id`, p.ID, o.secondFactor.Add(-time.Hour)).Scan(&p.ID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		p.TOTPSecret = random(20)
		sealed, err := credential.SealTOTP(MFAKey, p.ID, p.TOTPSecret)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(t.Context(), "INSERT INTO second_factors (user_id, secret_ciphertext, confirmed_at) VALUES ($1, $2, $3)",
			p.ID, sealed, *o.secondFactor); err != nil {
			return err
		}
		codes, hashes, err := credential.NewRecoveryCodes()
		if err != nil {
			return err
		}
		p.RecoveryCodes = codes[:]
		_, err = tx.Exec(t.Context(), "INSERT INTO recovery_codes (user_id, code_hash) SELECT $1, unnest($2::bytea[])", p.ID, hashes[:])
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func random(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b) // nunca falha: sem aleatoriedade, o Go encerra o programa
	return b
}
