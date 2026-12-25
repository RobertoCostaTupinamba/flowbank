package testkit_test

import (
	"slices"
	"sync"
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

// Duas pessoas entrando ao mesmo tempo com o mesmo relógio não podem receber o mesmo código.
func TestClockNeverRepeatsACode(t *testing.T) {
	secret := []byte("12345678901234567890")
	for range 200 {
		var clock testkit.Clock
		step := time.Now().Unix() / 30
		got, want := make([]string, 20), make([]string, 20)
		var callers sync.WaitGroup
		for i := range got {
			want[i] = totp.Code(secret, step+1+int64(i))
			callers.Go(func() { got[i] = clock.NextCode(secret) })
		}
		callers.Wait()
		if time.Now().Unix()/30 != step { // a hora real também virou o intervalo: não há o que comparar
			continue
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatalf("got  %v\nwant %v", got, want)
		}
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
