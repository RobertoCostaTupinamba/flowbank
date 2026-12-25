package credential

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/argon2"
)

func slot(t *testing.T) *Slot {
	t.Helper()
	s, err := AcquireSlot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Release)
	return s
}

func TestVerify(t *testing.T) {
	s := slot(t)
	password := rand.Text()
	hash, err := s.Hash(password)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatalf("unexpected parameters in %q", hash)
	}
	// O que está escrito no hash é o que foi calculado.
	parts := strings.Split(hash, "$")
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) != 16 {
		t.Fatalf("salt of %d bytes, %v; want 16", len(salt), err)
	}
	if want := base64.RawStdEncoding.EncodeToString(argon2.IDKey([]byte(password), salt, 2, 19*1024, 1, 32)); parts[5] != want {
		t.Error("the digest was not computed with the written parameters")
	}
	if ok, err := s.Verify(hash, password); !ok || err != nil {
		t.Errorf("right password: %v, %v", ok, err)
	}
	if ok, err := s.Verify(hash, password+"x"); ok || err != nil {
		t.Errorf("wrong password: %v, %v", ok, err)
	}
	other, err := s.Hash(password)
	if err != nil || other == hash {
		t.Errorf("same password gave the same hash, %v", err)
	}
}

func TestVerifyTamperedHash(t *testing.T) {
	s := slot(t)
	password := rand.Text()
	hash, err := s.Hash(password)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(hash, "$") // "", argon2id, v=19, parâmetros, sal, resumo
	if len(parts) != 6 {
		t.Fatalf("%d fields in the hash, want 6", len(parts))
	}
	flip := func(field int) string {
		p := append([]string(nil), parts...)
		first := byte('A')
		if p[field][0] == 'A' {
			first = 'B'
		}
		p[field] = string(first) + p[field][1:]
		return strings.Join(p, "$")
	}
	for name, h := range map[string]string{"salt": flip(4), "digest": flip(5)} {
		if ok, err := s.Verify(h, password); ok || err != nil {
			t.Errorf("tampered %s: %v, %v; want false without error", name, ok, err)
		}
	}
	for name, h := range map[string]string{
		"empty":             "",
		"disabled account":  "!",
		"other algorithm":   strings.Replace(hash, "argon2id", "argon2i", 1),
		"huge memory":       strings.Replace(hash, "m=19456", "m=4194304", 1),
		"weaker parameters": strings.Replace(hash, "m=19456,t=2", "m=8,t=1", 1),
		"no digest":         strings.Join(parts[:5], "$") + "$",
		"short digest":      hash[:len(hash)-8],
		"trailing garbage":  hash + "$x",
	} {
		ok, err := s.Verify(h, password)
		if ok || err == nil {
			t.Errorf("%s: %v, %v; want an error", name, ok, err)
		}
		if err != nil && (strings.Contains(err.Error(), password) || (h != "" && len(h) > 1 && strings.Contains(err.Error(), h))) {
			t.Errorf("%s: error leaks the hash or the password", name)
		}
	}
}

func TestAtMostFourSlots(t *testing.T) {
	var held, highest atomic.Int32
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			s, err := AcquireSlot(t.Context())
			if err != nil {
				t.Error(err)
				return
			}
			now := held.Add(1)
			for old := highest.Load(); now > old && !highest.CompareAndSwap(old, now); old = highest.Load() {
			}
			time.Sleep(20 * time.Millisecond)
			held.Add(-1)
			s.Release()
		})
	}
	wg.Wait()
	if highest.Load() != 4 {
		t.Fatalf("%d slots held together, want 4", highest.Load())
	}
}

func TestGivingUpDoesNotConsumeASlot(t *testing.T) {
	var taken []*Slot
	for range 4 {
		taken = append(taken, slot(t))
	}
	for range 10 {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Millisecond)
		s, err := AcquireSlot(ctx)
		cancel()
		if s != nil || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("with every slot taken: %v, %v", s, err)
		}
	}
	for _, s := range taken {
		s.Release()
	}
	// Com o contexto já encerrado não há vaga, mesmo com todas livres.
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	for range 50 {
		if s, err := AcquireSlot(ended); s != nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("ended context: %v, %v", s, err)
		}
	}
	for range 4 {
		slot(t)
	}
}

func TestReleaseTwiceFreesOneSlot(t *testing.T) {
	var taken []*Slot
	for range 4 {
		taken = append(taken, slot(t))
	}
	taken[0].Release()
	taken[0].Release()
	slot(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := AcquireSlot(ctx); err == nil {
		t.Fatal("releasing twice freed two slots")
	}
}

// Sem a vaga, o cálculo escaparia do limite de memória.
func TestReleasedSlotCannotCompute(t *testing.T) {
	s := slot(t)
	hash, err := s.Hash("a password")
	if err != nil {
		t.Fatal(err)
	}
	s.Release()
	if _, err := s.Hash("a password"); err == nil {
		t.Error("Hash worked after Release")
	}
	if ok, err := s.Verify(hash, "a password"); ok || err == nil {
		t.Errorf("Verify after Release: %v, %v", ok, err)
	}
}

func TestTOTPSecretBelongsToOnePerson(t *testing.T) {
	key, secret := make([]byte, 32), make([]byte, 20)
	_, _ = rand.Read(key)
	_, _ = rand.Read(secret)
	ana, bia := uuid.New(), uuid.New()
	sealed, err := SealTOTP(key, ana, secret)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, secret) {
		t.Fatal("the secret is readable in the sealed value")
	}
	if got, err := OpenTOTP(key, ana, sealed); err != nil || !bytes.Equal(got, secret) {
		t.Fatalf("own secret does not open: %v", err)
	}
	if got, err := OpenTOTP(key, bia, sealed); err == nil || got != nil {
		t.Error("the secret of Ana opened with the id of Bia")
	}
	otherKey := bytes.Clone(key)
	otherKey[0] ^= 1
	if _, err := OpenTOTP(otherKey, ana, sealed); err == nil {
		t.Error("opened with another key")
	}
	for i := range sealed {
		bad := bytes.Clone(sealed)
		bad[i] ^= 1
		if _, err := OpenTOTP(key, ana, bad); err == nil {
			t.Errorf("opened with byte %d changed", i)
		}
	}
	for n := range sealed {
		if _, err := OpenTOTP(key, ana, sealed[:n]); err == nil {
			t.Errorf("opened with only %d bytes", n)
		}
	}
	again, err := SealTOTP(key, ana, secret)
	if err != nil || bytes.Equal(again, sealed) {
		t.Errorf("sealing twice gave the same bytes, %v", err)
	}
}

// AES-128 e AES-192 também existem: uma chave curta não pode passar em silêncio.
func TestTOTPKeyIs32Bytes(t *testing.T) {
	for _, n := range []int{0, 16, 24, 31, 33} {
		if _, err := SealTOTP(make([]byte, n), uuid.New(), []byte("secret")); err == nil {
			t.Errorf("sealed with a key of %d bytes", n)
		}
	}
}

func TestNewRecoveryCodes(t *testing.T) {
	codes, hashes, err := NewRecoveryCodes()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for i, code := range codes {
		// 80 bits em base32 são 16 letras.
		if len(code) != 16 || strings.Trim(code, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
			t.Errorf("code %d has an unexpected format", i)
		}
		if seen[code] {
			t.Errorf("code %d repeats", i)
		}
		seen[code] = true
		if want := sha256.Sum256([]byte(code)); !bytes.Equal(hashes[i], want[:]) {
			t.Errorf("hash %d is not the SHA-256 of its code", i)
		}
	}
}
