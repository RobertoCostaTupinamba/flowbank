package deposits_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"flowbank/core/internal/deposits"
)

func TestWebhook(t *testing.T) {
	const path = "/webhooks/provider"
	webhook, err := deposits.WebhookHandler(nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		method, path string
		size, status int
		code         string
	}{
		"not available yet": {http.MethodPost, path, 16 << 10, http.StatusNotImplemented, "internal_error"},
		"body too large":    {http.MethodPost, path, 16<<10 + 1, http.StatusBadRequest, "invalid_request"},
		"other method":      {http.MethodGet, path, 0, http.StatusNotFound, "not_found"},
		"other path":        {http.MethodPost, path + "/x", 2, http.StatusNotFound, "not_found"},
	} {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			webhook.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), tc.method, tc.path, strings.NewReader(strings.Repeat("a", tc.size))))
			var body struct{ Code string }
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != tc.status || body.Code != tc.code ||
				w.Header().Get("Content-Type") != "application/problem+json" {
				t.Errorf("got %d %v %q, want %d %s", w.Code, w.Header(), w.Body, tc.status, tc.code)
			}
		})
	}
}
