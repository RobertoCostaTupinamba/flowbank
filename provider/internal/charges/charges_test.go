package charges

import (
	"crypto/ed25519"
	"testing"
	"time"

	"github.com/google/uuid"
)

// O exemplo de contratos-eventos.md#endereço-de-pagamento.
func TestToken(t *testing.T) {
	seed := make([]byte, ed25519.SeedSize)
	for i := range seed {
		seed[i] = byte(i + 1)
	}
	got := Token(ed25519.NewKeyFromSeed(seed), uuid.MustParse("019b5170-0a00-7000-8000-000000000001"))
	if got != "7XZMTQSPVeWM3DCbZfsFcJRpl5JYIreqFPdXiYi2YTk" {
		t.Error(got)
	}
}

// A assinatura tem resolução de segundos: a repetição nunca sai no mesmo segundo da tentativa.
func TestRetryInAnotherSecond(t *testing.T) {
	second := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ now, base, want time.Duration }{
		{0, 10 * time.Millisecond, time.Second},
		{999 * time.Millisecond, 10 * time.Millisecond, 1009 * time.Millisecond},
		{500 * time.Millisecond, 700 * time.Millisecond, 1200 * time.Millisecond},
	} {
		if at, _ := retryAt(1, tc.base, second.Add(tc.now), second); at.Sub(second) != tc.want {
			t.Errorf("%+v: %v", tc, at.Sub(second))
		}
	}
}

func TestRetryAt(t *testing.T) {
	happened := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		attempts int
		after    time.Duration // quando falhou, contado de happened
		want     time.Duration // zero: desiste
	}{
		{1, 0, 2 * time.Second},
		{2, 0, 4 * time.Second},
		{3, 0, 8 * time.Second},
		{9, 0, 512 * time.Second},
		{10, 0, 10 * time.Minute},
		{1000, 0, 10 * time.Minute},
		{150, 24*time.Hour - 10*time.Minute, 10 * time.Minute},
		{150, 24*time.Hour - 10*time.Minute + time.Second, 0},
	} {
		now := happened.Add(tc.after)
		at, again := retryAt(tc.attempts, 2*time.Second, now, happened)
		if again != (tc.want != 0) || again && at.Sub(now) != tc.want {
			t.Errorf("%+v: %v, %v", tc, at.Sub(now), again)
		}
	}
}
