package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"flowbank/core/internal/adminapi"
	"flowbank/core/internal/web"
)

// spy fica no lugar dos módulos, atrás das rotas de verdade.
type spy struct {
	adminapi.StrictServerInterface
	seen chan string
}

func (s spy) Login(ctx context.Context, _ adminapi.LoginRequestObject) (adminapi.LoginResponseObject, error) {
	s.seen <- web.ClientIP(ctx)
	return nil, web.ErrNotImplemented
}

// Os módulos contam tentativas por IP e só recebem o ctx.
func TestClientIPReachesTheHandlers(t *testing.T) {
	s := spy{seen: make(chan string, 1)}
	server := httptest.NewServer(web.Handler("admin", routes(s), nil, nil))
	defer server.Close()
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}} // cada pedido, uma conexão e uma porta
	for _, path := range []string{"/v1/sessions"} {
		for _, forged := range []string{"", "203.0.113.9"} {
			r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+path, strings.NewReader("{}"))
			if err != nil {
				t.Fatal(err)
			}
			if forged != "" {
				for _, name := range []string{"X-Forwarded-For", "X-Real-IP", "True-Client-IP"} {
					r.Header.Set(name, forged)
				}
				r.Header.Set("Forwarded", "for="+forged)
			}
			res, err := client.Do(r)
			if err != nil {
				t.Fatal(err)
			}
			_ = res.Body.Close()
			if res.StatusCode != http.StatusNotImplemented {
				t.Fatalf("%s: got %d, the handler was not reached", path, res.StatusCode)
			}
			if ip := <-s.seen; ip != "127.0.0.1" {
				t.Errorf("%s, forged %q: the handler sees %q, want 127.0.0.1", path, forged, ip)
			}
		}
	}
}
