package web_test

import (
	"net/http"
	"strings"
	"testing"

	"flowbank/core/internal/web"
)

func TestText(t *testing.T) {
	for name, tc := range map[string]struct {
		value    string
		min, max int
		want     string
		ok       bool
	}{
		"trimmed":                    {"  Ana  ", 1, 80, "Ana", true},
		"space inside stays":         {"Ana  Lima", 1, 80, "Ana  Lima", true},
		"only spaces":                {" \t\u00a0\n ", 1, 80, "", false},
		"only spaces, optional":      {"   ", 0, 140, "", true},
		"80 emojis":                  {strings.Repeat("😀", 80), 1, 80, strings.Repeat("😀", 80), true},
		"81 emojis":                  {strings.Repeat("😀", 81), 1, 80, "", false},
		"spaces around do not count": {" " + strings.Repeat("a", 80) + " ", 1, 80, strings.Repeat("a", 80), true},
		"too short":                  {"ab", 3, 80, "", false},
		"NUL":                        {"a\x00b", 1, 80, "", false},
		"line break":                 {"a\nb", 1, 80, "", false},
		"DEL":                        {"a\x7fb", 1, 80, "", false},
		"C1 control":                 {"a\u0085b", 1, 80, "", false},
		"not UTF-8":                  {"a\xffb", 1, 80, "", false}, // o PostgreSQL recusaria, e viraria 500
	} {
		t.Run(name, func(t *testing.T) {
			got, problem := web.Text(tc.value, tc.min, tc.max)
			if got != tc.want || (problem == "") != tc.ok {
				t.Errorf("got %q, %q; want %q, accepted: %v", got, problem, tc.want, tc.ok)
			}
		})
	}
}

func TestSharedProblems(t *testing.T) {
	for name, tc := range map[string]struct {
		err    web.Problem
		status int
		code   string
		fields []string
	}{
		"not found":          {web.ErrNotFound, 404, "not_found", nil},
		"step-up":            {web.ErrStepUpRequired, 403, "step_up_required", nil},
		"wallets not found":  {web.NotFoundIn("source_wallet_id", "destination_wallet_id"), 404, "not_found", []string{"source_wallet_id", "destination_wallet_id"}},
		"one wallet missing": {web.NotFoundIn("wallet_id"), 404, "not_found", []string{"wallet_id"}},
	} {
		t.Run(name, func(t *testing.T) {
			p := wantProblem(t, post(open(func(w http.ResponseWriter, r *http.Request) { web.WriteError(w, r, tc.err) })), tc.status, tc.code)
			if len(p.Fields) != len(tc.fields) {
				t.Errorf("fields = %v, want %v", p.Fields, tc.fields)
			}
			for _, f := range tc.fields {
				if p.Fields[f] == "" {
					t.Errorf("no message for %s", f)
				}
			}
		})
	}
}
