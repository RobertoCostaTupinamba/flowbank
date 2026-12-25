package cli_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"rsc.io/qr"

	"flowbank/core/internal/identity/cli"
	"flowbank/core/internal/identity/credential"
	"flowbank/core/internal/session/sessiontest"
	"flowbank/pkg/platform/totp"
)

const password = "uma senha bem longa" //nolint:gosec // só existe no teste

type command func(context.Context, io.Reader, io.Writer, *pgxpool.Pool) error

// answer decide o que digitar depois de ver a tela.
type answer func(screen string) string

// person lê a tela e responde uma linha por pergunta. Sem mais respostas, fecha a entrada.
type person struct {
	screen  bytes.Buffer
	answers []answer
}

func (p *person) Write(b []byte) (int, error) { return p.screen.Write(b) }

func (p *person) Read(b []byte) (int, error) {
	if len(p.answers) == 0 {
		return 0, io.EOF
	}
	line := p.answers[0](p.screen.String()) + "\n"
	p.answers = p.answers[1:]
	return copy(b, line), nil
}

func says(lines ...string) (answers []answer) {
	for _, line := range lines {
		answers = append(answers, func(string) string { return line })
	}
	return answers
}

var (
	keyLine      = regexp.MustCompile(`\b[A-Z2-7]{32}\b`)
	recoveryLine = regexp.MustCompile(`\b[A-Z2-7]{16}\b`)
)

func secretOn(t *testing.T, screen string) []byte {
	t.Helper()
	secret, err := base32.StdEncoding.DecodeString(keyLine.FindString(screen))
	if err != nil || len(secret) != 20 {
		t.Fatalf("no 160-bit key on the screen: %v\n%s", err, screen)
	}
	return secret
}

func TestAdmin(t *testing.T) {
	d := sessiontest.Start(t)
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	if err := os.WriteFile(filepath.Join(os.Getenv("SECRETS_DIR"), "mfa_key"), key, 0o600); err != nil {
		t.Fatal(err)
	}
	value := func(t *testing.T, dest any, sql string, args ...any) {
		t.Helper()
		if err := d.Owner.QueryRow(t.Context(), sql, args...).Scan(dest); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	count := func(t *testing.T, sql string, args ...any) (n int) {
		t.Helper()
		value(t, &n, "SELECT count(*) FROM "+sql, args...)
		return n
	}
	find := func(t *testing.T, email string) (id uuid.UUID) {
		t.Helper()
		value(t, &id, "SELECT id FROM users WHERE email = $1", email)
		return id
	}
	rightCode := func(screen string) string {
		code := totp.Code(secretOn(t, screen), time.Now().Unix()/30)
		return code[:3] + " " + code[3:] // como os aplicativos mostram
	}
	wrongCode := func(screen string) string {
		secret, now := secretOn(t, screen), time.Now().Unix()/30
		for _, code := range []string{"000000", "111111", "222222", "333333", "444444"} { // no máximo 4 são válidos agora
			if code != totp.Code(secret, now-1) && code != totp.Code(secret, now) && code != totp.Code(secret, now+1) && code != totp.Code(secret, now+2) {
				return code
			}
		}
		panic("unreachable")
	}
	run := func(t *testing.T, c command, answers ...answer) (screen string, err error) {
		t.Helper()
		p := &person{answers: answers}
		err = c(t.Context(), p, p, d.Owner)
		if screen = p.screen.String(); strings.Contains(screen, password) || err != nil && strings.Contains(err.Error(), password) {
			t.Error("the password is on the screen")
		}
		return screen, err
	}
	create := func(t *testing.T, email string) uuid.UUID {
		t.Helper()
		if _, err := run(t, cli.CreateAdmin, append(says(email, "Ana", password, password), rightCode)...); err != nil {
			t.Fatal(err)
		}
		return find(t, email)
	}
	// wantFactor confere que o que vale no banco é o que apareceu na tela.
	wantFactor := func(t *testing.T, id uuid.UUID, screen string) {
		t.Helper()
		var sealed []byte
		value(t, &sealed, "SELECT secret_ciphertext FROM second_factors WHERE user_id = $1 AND confirmed_at IS NOT NULL AND pending_ciphertext IS NULL", id)
		if secret, err := credential.OpenTOTP(key, id, sealed); err != nil || !bytes.Equal(secret, secretOn(t, screen)) {
			t.Errorf("the stored secret is not the one on the screen: %v", err)
		}
		var step int64 // o código digitado agora não vale de novo no login
		value(t, &step, "SELECT last_used_step FROM second_factors WHERE user_id = $1", id)
		if now := time.Now().Unix() / 30; step < now-1 || step > now {
			t.Errorf("last_used_step = %d, want the step of the code, about %d", step, now)
		}
		codes := recoveryLine.FindAllString(screen, -1)
		if len(codes) != 10 || count(t, "recovery_codes WHERE user_id = $1", id) != 10 {
			t.Fatalf("%d codes on the screen, %d stored; want 10", len(codes), count(t, "recovery_codes WHERE user_id = $1", id))
		}
		for _, code := range codes {
			hash := sha256.Sum256([]byte(code))
			if count(t, "recovery_codes WHERE user_id = $1 AND code_hash = $2 AND used_at IS NULL", id, hash[:]) != 1 {
				t.Errorf("code %s is not stored", code)
			}
		}
	}
	events := func(t *testing.T, action string, id uuid.UUID) int {
		t.Helper()
		return count(t, `outbox_events WHERE type = 'core.security.recorded.v1' AND data = jsonb_build_object(
			'action', $1::text, 'actor_user_id', null, 'subject_user_id', $2::uuid, 'process', 'core_owner', 'details', '{}'::jsonb)`, action, id)
	}

	t.Run("create", func(t *testing.T) {
		nothingYet := func(next answer) answer {
			return func(screen string) string {
				if n := count(t, "users") + count(t, "second_factors") + count(t, "recovery_codes") + count(t, "outbox_events"); n != 0 {
					t.Errorf("%d rows before a right code", n)
				}
				return next(screen)
			}
		}
		screen, err := run(t, cli.CreateAdmin, append(says(" Ana@Example.com ", " Ana Lima ", password, password), nothingYet(wrongCode), nothingYet(rightCode))...)
		if err != nil {
			t.Fatal(err)
		}
		id := find(t, "ana@example.com")
		if count(t, "users WHERE id = $1 AND role = 'admin' AND display_name = 'Ana Lima' AND disabled_at IS NULL", id) != 1 {
			t.Error("the account is not an administrator called Ana Lima")
		}
		var hash string
		value(t, &hash, "SELECT password_hash FROM users WHERE id = $1", id)
		slot, err := credential.AcquireSlot(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer slot.Release()
		if ok, err := slot.Verify(hash, password); !ok || err != nil {
			t.Errorf("the password does not open the account: %v, %v", ok, err)
		}
		wantFactor(t, id, screen)
		if n := events(t, "admin_created", id); n != 1 {
			t.Errorf("%d admin_created events, want 1", n)
		}
		wantQR(t, screen, "otpauth://totp/FlowBank:ana@example.com?issuer=FlowBank&secret="+keyLine.FindString(screen))
	})

	t.Run("the password is asked again until it serves", func(t *testing.T) {
		const email = "again@example.com"
		seen := 0
		after := func(want, line string) answer { // confere o que a tela disse desde a última resposta conferida
			return func(screen string) string {
				if said := screen[seen:]; !strings.Contains(said, want) {
					t.Errorf("the screen says %q, want %q", said, want)
				}
				seen = len(screen)
				return line
			}
		}
		if _, err := run(t, cli.CreateAdmin, append(says(email, "Ana"),
			after("no mínimo 12 caracteres", "curta"),
			after("12 a 128", "qwertyqwerty"),
			after("mais usadas", email+"!!"),
			after("e-mail", password),
			after("de novo", password+"!"),
			after("não são iguais", password),
			after("de novo", password),
			rightCode)...); err != nil {
			t.Fatal(err)
		}
		find(t, email)
	})

	t.Run("create refused", func(t *testing.T) {
		create(t, "taken@example.com")
		before := count(t, "users")
		for name, tc := range map[string]struct {
			answers []answer
			want    string
		}{
			"e-mail taken":      {says("TAKEN@example.com"), "já tem conta"},
			"e-mail without @":  {says("ana"), "e-mail"},
			"e-mail with space": {says("ana maria@example.com"), "e-mail"},
			"e-mail with two @": {says("ana@maria@example.com"), "e-mail"},
			"e-mail too long":   {says(strings.Repeat("a", 243) + "@example.com"), "e-mail"},
			"no name":           {says("new@example.com", "  "), "nome"},
			"name too long":     {says("new@example.com", strings.Repeat("é", 81)), "nome"},
			"no password":       {says("new@example.com", "Ana"), "nada foi gravado"},
			"gives up":          {append(says("new@example.com", "Ana", password, password), wrongCode), "nada foi gravado"},
			"taken meanwhile": {append(says("race@example.com", "Ana", password, password), func(screen string) string {
				if _, err := d.Owner.Exec(t.Context(), "INSERT INTO users (email, display_name, password_hash) VALUES ('race@example.com', 'x', '!')"); err != nil {
					t.Error(err)
				}
				before++
				return rightCode(screen)
			}), "já tem conta"},
		} {
			t.Run(name, func(t *testing.T) {
				if _, err := run(t, cli.CreateAdmin, tc.answers...); err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("got %v, want %q", err, tc.want)
				}
				if n := count(t, "users"); n != before {
					t.Errorf("%d users, want %d", n, before)
				}
			})
		}
	})

	t.Run("reset", func(t *testing.T) {
		id := create(t, "reset@example.com")
		if _, err := d.Owner.Exec(t.Context(), `INSERT INTO sessions (token_hash, user_id, audience, stage, expires_at)
			VALUES (sha256('x'), $1, 'admin', 'full', now() + interval '1 hour')`, id); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Owner.Exec(t.Context(), `UPDATE second_factors SET pending_ciphertext = 'x', pending_expires_at = now() WHERE user_id = $1`, id); err != nil {
			t.Fatal(err)
		}
		untouched := "users u JOIN sessions s ON s.user_id = u.id JOIN second_factors f ON f.user_id = u.id WHERE u.id = $1 AND browser_epoch = 0 AND pending_ciphertext IS NOT NULL"
		if _, err := run(t, cli.ResetAdmin, append(says("reset@example.com"), wrongCode)...); err == nil || !strings.Contains(err.Error(), "nada foi gravado") {
			t.Errorf("gave up: got %v", err)
		}
		if count(t, untouched, id) != 1 {
			t.Error("something changed without a right code")
		}
		screen, err := run(t, cli.ResetAdmin, append(says(" RESET@example.com"), rightCode)...)
		if err != nil {
			t.Fatal(err)
		}
		wantFactor(t, id, screen)
		wantQR(t, screen, "otpauth://totp/FlowBank:reset@example.com?issuer=FlowBank&secret="+keyLine.FindString(screen))
		if count(t, "sessions WHERE user_id = $1", id) != 0 || count(t, "users WHERE id = $1 AND browser_epoch = 1", id) != 1 || events(t, "admin_reset", id) != 1 {
			t.Error("want no session, browser_epoch 1 and one admin_reset event")
		}
	})

	t.Run("cancelled while recording", func(t *testing.T) { // no COMMIT, o resultado seria desconhecido
		create(t, "cancel@example.com")
		ctx, cancel := context.WithCancel(t.Context())
		p := &person{answers: append(says("cancel@example.com"), func(screen string) string {
			cancel()
			return rightCode(screen)
		})}
		if err := cli.ResetAdmin(ctx, p, p, d.Owner); !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "pode ter sido gravada") {
			t.Errorf("got %v", err)
		}
	})

	t.Run("no mfa_key", func(t *testing.T) {
		t.Setenv("SECRETS_DIR", t.TempDir())
		for name, c := range map[string]command{"create": cli.CreateAdmin, "reset": cli.ResetAdmin} {
			if screen, err := run(t, c); screen != "" || err == nil || !strings.Contains(err.Error(), "mfa_key") {
				t.Errorf("%s: got %v after asking %q", name, err, screen)
			}
		}
	})

	t.Run("remove", func(t *testing.T) {
		id := create(t, "remove@example.com")
		if _, err := run(t, cli.RemoveAdmin, says(" Remove@example.com")...); err != nil {
			t.Fatal(err)
		}
		if count(t, "users WHERE id = $1 AND disabled_at IS NOT NULL", id) != 1 || count(t, "second_factors WHERE user_id = $1", id) != 0 || events(t, "admin_removed", id) != 1 {
			t.Error("want the account disabled, no second factor and one admin_removed event")
		}
	})

	// Outro terminal remove a mesma pessoa e só confirma quando este comando já a encontrou e espera pela linha dela.
	for name, tc := range map[string]struct {
		run     command
		answers []answer
	}{
		"reset":  {cli.ResetAdmin, append(says("reset-race@example.com"), rightCode)},
		"remove": {cli.RemoveAdmin, says("remove-race@example.com")},
	} {
		t.Run(name+" crosses a removal", func(t *testing.T) {
			id := create(t, name+"-race@example.com")
			tx, err := d.Owner.Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
			// Com a máquina ocupada, o outro comando pode levar mais que os 2 s de costume até chegar à trava.
			if _, err := tx.Exec(t.Context(), "SET LOCAL idle_in_transaction_session_timeout = '30s'"); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(t.Context(), "SELECT remove_admin($1)", id); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() {
				_, err := run(t, tc.run, tc.answers...)
				done <- err
			}()
			for count(t, "pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'") == 0 {
				select {
				case err := <-done:
					t.Fatalf("did not wait for the removal: %v", err)
				case <-time.After(10 * time.Millisecond):
				}
			}
			if err := tx.Commit(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err == nil || !strings.Contains(err.Error(), "não há administrador ativo") {
				t.Errorf("got %v", err)
			}
			if count(t, "second_factors WHERE user_id = $1", id) != 0 || events(t, "admin_reset", id) != 0 || events(t, "admin_removed", id) != 1 {
				t.Error("the removed administrator changed")
			}
		})
	}

	for name, c := range map[string]command{"reset": cli.ResetAdmin, "remove": cli.RemoveAdmin} {
		t.Run(name+" refused", func(t *testing.T) {
			var customer string
			value(t, &customer, "SELECT email FROM users WHERE id = $1", d.AddUser(t, "customer"))
			for _, email := range []string{customer, "remove@example.com", "nobody@example.com"} {
				if _, err := run(t, c, says(email)...); err == nil || !strings.Contains(err.Error(), "não há administrador ativo") {
					t.Errorf("%s: got %v", email, err)
				}
			}
		})
	}
}

// wantQR lê os quadrados da tela, dois por letra na vertical, e compara com o QR code de uri.
func wantQR(t *testing.T, screen, uri string) {
	t.Helper()
	want, err := qr.Encode(uri, qr.L)
	if err != nil {
		t.Fatal(err)
	}
	var rows [][]rune
	for line := range strings.Lines(screen) {
		if inner, ok := strings.CutPrefix(line, "\x1b[30;107m"); ok { // preto no branco, qualquer que seja o tema
			rows = append(rows, []rune(strings.TrimSuffix(inner, "\x1b[0m\n")))
		}
	}
	const margin = 4 // o mínimo da norma
	if width := want.Size + 2*margin; len(rows) != (width+1)/2 || len(rows[0]) != width {
		t.Fatalf("%d rows, want %d", len(rows), (width+1)/2)
	}
	for y := range want.Size + 2*margin {
		for x := range want.Size + 2*margin {
			r := rows[y/2][x]
			black := r == '█' || r == '▀' && y%2 == 0 || r == '▄' && y%2 == 1
			if black != want.Black(x-margin, y-margin) {
				t.Fatalf("wrong square at %d,%d", x-margin, y-margin)
			}
		}
	}
}
