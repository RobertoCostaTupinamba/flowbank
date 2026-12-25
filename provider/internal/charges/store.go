// Package charges guarda as cobranças e as contas fictícias no SQLite do provider e envia os webhooks. O serviço e os
// comandos do operador abrem o mesmo arquivo.
package charges

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	driver "modernc.org/sqlite"
	code "modernc.org/sqlite/lib"
)

// As situações de uma cobrança.
const (
	Pending  = "pending"
	Paid     = "paid"
	Declined = "declined"
	Expired  = "expired"
	Returned = "returned"
)

var (
	ErrNotFound = errors.New("cobrança não encontrada")
	ErrConflict = errors.New("a referência já tem uma cobrança de outro valor")
	ErrAccount  = errors.New("conta fictícia inexistente")
	ErrFunds    = errors.New("saldo insuficiente")
	ErrNotPaid  = errors.New("só uma cobrança paga pode ser devolvida, e uma vez")
	ErrCursor   = errors.New("cursor inválido")
	ErrTooMuch  = errors.New("o saldo passaria do maior valor que se guarda")
)

// stamp tem largura fixa, para que a ordem do texto seja a do tempo.
const stamp = "2006-01-02T15:04:05.000000Z"

const pageSize = 100

// Charge é uma cobrança. SettledAt é zero se ela não foi paga.
type Charge struct {
	ID          string
	Reference   uuid.UUID
	AmountCents int64
	Status      string
	Payer       string
	SettledAt   time.Time
}

// Account é uma conta fictícia, de onde o dinheiro sai.
type Account struct{ ID, Name string }

// Store é o arquivo aberto.
type Store struct{ DB *sql.DB }

// write roda f em uma transação, que já começa pedindo a escrita, depois de vencer o que passou do prazo: ninguém lê
// nem paga uma cobrança vencida como se estivesse aberta. Com o arquivo ocupado por outro processo, insiste enquanto
// ctx deixar.
func (s Store) write(ctx context.Context, f func(tx *sql.Tx, now time.Time) error) error {
	for {
		err := s.try(ctx, f)
		var e *driver.Error
		if !errors.As(err, &e) || e.Code()&0xff != code.SQLITE_BUSY {
			return err
		}
		select {
		case <-ctx.Done():
			return errors.Join(ctx.Err(), err)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func (s Store) try(ctx context.Context, f func(*sql.Tx, time.Time) error) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // sem efeito depois do COMMIT
	now := time.Now().UTC()
	if err := expire(ctx, tx, now); err != nil {
		return err
	}
	if err := f(tx, now); err != nil {
		return err
	}
	return tx.Commit()
}

func expire(ctx context.Context, tx *sql.Tx, now time.Time) error {
	due, err := query(ctx, tx, "WHERE status = 'pending' AND expires_at <= ?", now.Format(stamp))
	if err != nil {
		return err
	}
	for _, c := range due {
		c.Status = Expired
		if err := settle(ctx, tx, c, now); err != nil {
			return err
		}
	}
	return nil
}

// settle grava o fim de uma cobrança pendente e, na mesma transação, o aviso dele.
func settle(ctx context.Context, tx *sql.Tx, c Charge, now time.Time) error {
	var payer, settledAt any
	if c.Status == Paid {
		payer, settledAt = c.Payer, now.Format(stamp)
	}
	if _, err := tx.ExecContext(ctx, "UPDATE charges SET status = ?, payer_account_id = ?, settled_at = ? WHERE id = ?",
		c.Status, payer, settledAt, c.ID); err != nil {
		return err
	}
	type data struct {
		ChargeID    string    `json:"charge_id"`
		Reference   uuid.UUID `json:"reference"`
		AmountCents int64     `json:"amount_cents"`
	}
	body, err := json.Marshal(struct {
		Type      string    `json:"type"`
		Timestamp time.Time `json:"timestamp"`
		Data      data      `json:"data"`
	}{"charge." + c.Status, now.Truncate(time.Second), data{c.ID, c.Reference, c.AmountCents}})
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO webhook_deliveries (id, charge_id, body, next_attempt_at) VALUES (?, ?, ?, ?)",
		"msg_"+rand.Text(), c.ID, string(body), now.Format(stamp))
	return err
}

func query(ctx context.Context, tx *sql.Tx, where string, args ...any) ([]Charge, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id, reference, amount_cents, status, coalesce(payer_account_id, ''), coalesce(settled_at, '') FROM charges "+where, args...) //nolint:gosec // where é sempre um texto deste pacote
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var found []Charge
	for rows.Next() {
		var c Charge
		var settledAt string
		if err := rows.Scan(&c.ID, &c.Reference, &c.AmountCents, &c.Status, &c.Payer, &settledAt); err != nil {
			return nil, err
		}
		if settledAt != "" {
			if c.SettledAt, err = time.Parse(stamp, settledAt); err != nil {
				return nil, err
			}
		}
		found = append(found, c)
	}
	return found, rows.Err()
}

func one(ctx context.Context, tx *sql.Tx, where string, arg any) (Charge, error) {
	found, err := query(ctx, tx, where, arg)
	if err == nil && len(found) == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return Charge{}, err
	}
	return found[0], nil
}

// Create cria a cobrança de reference, ou devolve a que já existe. Guarda o hash do token, inclusive na repetição, que
// só muda alguma coisa se a chave foi trocada.
func (s Store) Create(ctx context.Context, reference uuid.UUID, amount int64, token string, ttl time.Duration) (c Charge, err error) {
	err = s.write(ctx, func(tx *sql.Tx, now time.Time) error {
		c, err = one(ctx, tx, "WHERE reference = ?", reference.String())
		switch {
		case errors.Is(err, ErrNotFound):
			c = Charge{ID: "ch_" + rand.Text(), Reference: reference, AmountCents: amount, Status: Pending}
			_, err = tx.ExecContext(ctx, "INSERT INTO charges (id, reference, page_token_hash, amount_cents, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?)",
				c.ID, reference.String(), tokenHash(token), amount, now.Format(stamp), now.Add(ttl).Format(stamp))
		case err != nil:
		case c.AmountCents != amount:
			return ErrConflict
		default:
			_, err = tx.ExecContext(ctx, "UPDATE charges SET page_token_hash = ? WHERE id = ?", tokenHash(token), c.ID)
		}
		return err
	})
	return c, err
}

// ByReference devolve a cobrança de reference.
func (s Store) ByReference(ctx context.Context, reference uuid.UUID) (c Charge, err error) {
	err = s.write(ctx, func(tx *sql.Tx, _ time.Time) error {
		c, err = one(ctx, tx, "WHERE reference = ?", reference.String())
		return err
	})
	return c, err
}

// ByToken devolve a cobrança cujo endereço de pagamento leva token.
func (s Store) ByToken(ctx context.Context, token string) (c Charge, err error) {
	err = s.write(ctx, func(tx *sql.Tx, _ time.Time) error {
		c, err = one(ctx, tx, "WHERE page_token_hash = ?", tokenHash(token))
		return err
	})
	return c, err
}

// Paid lista, da mais antiga para a mais nova, as pagas a partir de from, com as que depois foram devolvidas. next
// vazio: acabou.
func (s Store) Paid(ctx context.Context, from time.Time, cursor string) (items []Charge, next string, err error) {
	after, id := "", ""
	if cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		var found bool
		after, id, found = strings.Cut(string(raw), " ")
		if err != nil || !found {
			return nil, "", ErrCursor
		}
	}
	// Para cima: uma paga antes de from, mesmo por uma fração de microssegundo, não entra.
	since := from.Add(time.Microsecond - 1).Truncate(time.Microsecond).UTC().Format(stamp)
	err = s.write(ctx, func(tx *sql.Tx, _ time.Time) error {
		items, err = query(ctx, tx, "WHERE settled_at >= ? AND (settled_at, id) > (?, ?) ORDER BY settled_at, id LIMIT ?",
			since, after, id, pageSize+1)
		return err
	})
	if len(items) > pageSize {
		items = items[:pageSize]
		last := items[pageSize-1]
		next = base64.RawURLEncoding.EncodeToString([]byte(last.SettledAt.Format(stamp) + " " + last.ID))
	}
	return items, next, err
}

// Pay debita account e marca a cobrança como paga. A que já não está pendente volta como está, sem novo débito.
func (s Store) Pay(ctx context.Context, token, account string) (c Charge, err error) {
	err = s.write(ctx, func(tx *sql.Tx, now time.Time) error {
		if c, err = one(ctx, tx, "WHERE page_token_hash = ?", tokenHash(token)); err != nil || c.Status != Pending {
			return err
		}
		debited, err := tx.ExecContext(ctx, "UPDATE payer_accounts SET balance_cents = balance_cents - ?1 WHERE id = ?2 AND balance_cents >= ?1", c.AmountCents, account)
		if err != nil {
			return err
		}
		if n, err := debited.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			if _, err := balance(ctx, tx, account); err != nil {
				return err
			}
			return ErrFunds
		}
		c.Status, c.Payer, c.SettledAt = Paid, account, now
		return settle(ctx, tx, c, now)
	})
	return c, err
}

// Decline recusa a cobrança pendente. A que já não está volta como está.
func (s Store) Decline(ctx context.Context, token string) (c Charge, err error) {
	err = s.write(ctx, func(tx *sql.Tx, now time.Time) error {
		if c, err = one(ctx, tx, "WHERE page_token_hash = ?", tokenHash(token)); err != nil || c.Status != Pending {
			return err
		}
		c.Status = Declined
		return settle(ctx, tx, c, now)
	})
	return c, err
}

// Return devolve o dinheiro de uma cobrança paga à conta que pagou. Não há webhook.
func (s Store) Return(ctx context.Context, reference uuid.UUID) (c Charge, err error) {
	err = s.write(ctx, func(tx *sql.Tx, _ time.Time) error {
		if c, err = one(ctx, tx, "WHERE reference = ?", reference.String()); err != nil {
			return err
		}
		if c.Status != Paid {
			return ErrNotPaid
		}
		c.Status = Returned
		if _, err := tx.ExecContext(ctx, "UPDATE charges SET status = 'returned' WHERE id = ?", c.ID); err != nil {
			return err
		}
		_, err := add(ctx, tx, c.Payer, c.AmountCents)
		return err
	})
	return c, err
}

// Accounts lista as contas fictícias.
func (s Store) Accounts(ctx context.Context) ([]Account, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT id, name FROM payer_accounts ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var all []Account
	for rows.Next() {
		var a Account
		if err := rows.Scan(&a.ID, &a.Name); err != nil {
			return nil, err
		}
		all = append(all, a)
	}
	return all, rows.Err()
}

// Fund repõe o saldo de uma conta fictícia e devolve o novo.
func (s Store) Fund(ctx context.Context, account string, cents int64) (total int64, err error) {
	err = s.write(ctx, func(tx *sql.Tx, _ time.Time) error {
		total, err = add(ctx, tx, account, cents)
		return err
	})
	return total, err
}

func balance(ctx context.Context, tx *sql.Tx, account string) (cents int64, err error) {
	err = tx.QueryRowContext(ctx, "SELECT balance_cents FROM payer_accounts WHERE id = ?", account).Scan(&cents)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrAccount
	}
	return cents, err
}

func add(ctx context.Context, tx *sql.Tx, account string, cents int64) (int64, error) {
	now, err := balance(ctx, tx, account)
	if err != nil {
		return 0, err
	}
	if cents > math.MaxInt64-now {
		return 0, ErrTooMuch
	}
	_, err = tx.ExecContext(ctx, "UPDATE payer_accounts SET balance_cents = ? WHERE id = ?", now+cents, account)
	return now + cents, err
}
