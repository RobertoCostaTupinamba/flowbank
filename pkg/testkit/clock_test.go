package testkit_test

import (
	"testing"
	"time"

	"flowbank/pkg/platform/totp"
	"flowbank/pkg/testkit"
)

// Cada código vale uma vez: sem o relógio do teste, o segundo só viria 30 segundos depois.
func TestClockGivesCodesWithoutWaiting(t *testing.T) {
	var clock testkit.Clock
	secret := []byte("12345678901234567890")
	last := time.Now().Unix()/30 - 1
	for i := range 5 {
		code := clock.NextCode(secret)
		step, ok := totp.Match(secret, code, clock.Now(), last)
		if !ok {
			t.Fatalf("code %d was refused", i)
		}
		if _, again := totp.Match(secret, code, clock.Now(), step); again {
			t.Fatalf("code %d is accepted twice", i)
		}
		last = step
	}
}

func TestClockMovesOnlyWhenTold(t *testing.T) {
	var clock testkit.Clock
	if off := time.Until(clock.Now()).Abs(); off > time.Second {
		t.Errorf("a new clock is %v off", off)
	}
	clock.Advance(24 * time.Hour)
	if off := (time.Until(clock.Now()) - 24*time.Hour).Abs(); off > time.Second {
		t.Errorf("after a day, %v off", off)
	}
}
