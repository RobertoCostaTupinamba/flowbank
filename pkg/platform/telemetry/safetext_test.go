package telemetry

import (
	"errors"
	"testing"
)

func TestSafeText(t *testing.T) {
	const private = "ana@example.com"
	for text, want := range map[string]string{
		"bad value: " + private + " (SQLSTATE 22P02)":                           "o banco recusou um valor (SQLSTATE 22P02)",
		"cut: " + private + " (SQLSTATE 22":                                     "o banco recusou um valor (SQLSTATE 22)",
		"failed to encode args[0]: " + private:                                  "um parâmetro não pôde ser codificado para o banco",
		"COPY failed: unable to encode \"" + private + "\" (SQLSTATE 57014)":    "um parâmetro não pôde ser codificado para o banco",
		"duplicate key value violates unique constraint \"x\" (SQLSTATE 23505)": "duplicate key value violates unique constraint \"x\" (SQLSTATE 23505)",
	} {
		if got := SafeText(errors.New(text)); got != want {
			t.Errorf("%s: got %q, want %q", text, got, want)
		}
	}
	if got := SafeText(nil); got != "" {
		t.Errorf("nil: got %q", got)
	}
}
