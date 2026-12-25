package totp

import (
	"testing"
	"time"
)

// O segredo dos vetores SHA-1 da RFC 6238, apêndice B.
var rfcSecret = []byte("12345678901234567890")

func TestCodeMatchesRFC6238(t *testing.T) {
	for _, tc := range []struct {
		unix int64
		want string // os 6 últimos dos 8 dígitos da RFC
	}{
		{59, "287082"},
		{1111111109, "081804"},
		{1111111111, "050471"},
		{1234567890, "005924"},
		{2000000000, "279037"},
		{20000000000, "353130"},
	} {
		if got := Code(rfcSecret, tc.unix/30); got != tc.want {
			t.Errorf("time %d: got %s, want %s", tc.unix, got, tc.want)
		}
	}
}

func TestMatch(t *testing.T) {
	now := time.Unix(1234567890, 0)
	const step = 1234567890 / 30
	for _, tc := range []struct {
		name     string
		code     string
		lastStep int64
		wantStep int64
		wantOK   bool
	}{
		{"current step", "005924", 0, step, true},
		{"previous step", Code(rfcSecret, step-1), 0, step - 1, true},
		{"next step", Code(rfcSecret, step+1), 0, step + 1, true},
		{"two steps behind", Code(rfcSecret, step-2), 0, 0, false},
		{"two steps ahead", Code(rfcSecret, step+2), 0, 0, false},
		{"step already used", "005924", step, 0, false},
		{"step before the last used", Code(rfcSecret, step-1), step, 0, false},
		{"next step after the last used", Code(rfcSecret, step+1), step, step + 1, true},
		{"wrong code", "000000", 0, 0, false},
		{"empty", "", 0, 0, false},
		{"without the leading zeros", "5924", 0, 0, false},
		{"extra digit", "0059240", 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := Match(rfcSecret, tc.code, now, tc.lastStep)
			if got != tc.wantStep || ok != tc.wantOK {
				t.Fatalf("got %d, %v; want %d, %v", got, ok, tc.wantStep, tc.wantOK)
			}
		})
	}
}
