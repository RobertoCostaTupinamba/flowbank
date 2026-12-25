package credential

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCheckPassword(t *testing.T) {
	const email = "ana@example.com"
	for name, tc := range map[string]struct {
		password, rule string // regra vazia: aceita
	}{
		"any composition":           {"minha vó faz pão", ""},
		"spaces at the ends":        {" abcdefghij ", ""}, // 12 só com os espaços: a senha não é aparada
		"11 characters":             {"xkcdxkcdxkc", "12 a 128"},
		"11 characters in 44 bytes": {strings.Repeat("🔑", 11), "12 a 128"},
		"12 characters in 48 bytes": {strings.Repeat("🔑", 12), ""},
		"128 characters":            {strings.Repeat("é", 128), ""},
		"129 characters":            {strings.Repeat("é", 129), "12 a 128"},
		"empty":                     {"", "12 a 128"},
		"control character":         {"uma senha\tlonga", "controle"},
		"invalid UTF-8":             {"a\xffbcdefghijkl", "inválidos"}, // o JSON nunca o reproduziria no login
		"first of the list":         {"123qweasdzxc", "mais usadas"},
		"list in capitals":          {"QWERTYQWERTY", "mais usadas"},
		"contains flowbank":         {"meu FlowBank 2026", "flowbank"},
		"contains the e-mail":       {"xx ANA@example.com xx", "e-mail"},
		"contains part of it":       {"ana e o example", ""},
	} {
		t.Run(name, func(t *testing.T) {
			err := CheckPassword(email, tc.password)
			if tc.rule == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.rule) {
				t.Fatalf("got %v, want the rule about %q", err, tc.rule)
			}
			if tc.password != "" && strings.Contains(err.Error(), tc.password) {
				t.Error("the error repeats the password")
			}
		})
	}
	if CheckPassword("ANA@example.com", "x ana@EXAMPLE.com x") == nil {
		t.Error("the case of the e-mail matters")
	}
}

// A ASVS 6.2.4 pede ao menos as 3.000 mais usadas entre as que a política aceitaria.
func TestCommonPasswords(t *testing.T) {
	_, passwords, _ := strings.Cut(commonPasswords, "\n\n")
	list := strings.Split(strings.TrimSuffix(passwords, "\n"), "\n")
	if len(list) < 3000 {
		t.Fatalf("%d passwords, want at least 3000", len(list))
	}
	for _, p := range list {
		if n := utf8.RuneCountInString(p); n < 12 || n > 128 || CheckPassword("x@example.com", p) == nil {
			t.Fatalf("%q is in the list and would never be compared", p)
		}
	}
}
