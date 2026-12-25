package provider_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"flowbank/internal/pki"
	"flowbank/provider"
)

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	return "localhost:" + port
}

func newCA(t *testing.T) *pki.CA {
	t.Helper()
	ca, err := pki.NewCA()
	if err != nil {
		t.Fatal(err)
	}
	return ca
}

// client confia em ca e apresenta o certificado que issue emite; sem issue, nenhum.
func client(t *testing.T, ca *pki.CA, issue func(string) (cert, key []byte, err error), name string) *http.Client {
	t.Helper()
	config := &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: x509.NewCertPool()}
	config.RootCAs.AppendCertsFromPEM(ca.CertPEM)
	if issue != nil {
		cert, key, err := issue(name)
		if err != nil {
			t.Fatal(err)
		}
		pair, err := tls.X509KeyPair(cert, key)
		if err != nil {
			t.Fatal(err)
		}
		// Sem isto, o cliente nem mostraria um certificado de autoridade que o servidor não pediu.
		config.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return &pair, nil }
	}
	transport := &http.Transport{TLSClientConfig: config}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport, Timeout: 15 * time.Second}
}

func request(t *testing.T, c *http.Client, method, url string, body io.Reader) (status int, header http.Header, content string, err error) {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	response, err := c.Do(r)
	if err != nil {
		return 0, nil, "", err
	}
	defer func() { _ = response.Body.Close() }()
	text, err := io.ReadAll(response.Body)
	return response.StatusCode, response.Header, string(text), err
}

func webhookKey(t *testing.T) []byte {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

func TestServe(t *testing.T) {
	ca, dir := newCA(t), t.TempDir()
	cert, key, err := ca.Server("localhost")
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string][]byte{"ca.crt": ca.CertPEM, "provider.crt": cert, "provider.key": key, "webhook.key": webhookKey(t)} {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	public, internal := freeAddr(t), freeAddr(t)
	t.Setenv("SECRETS_DIR", dir)
	t.Setenv("DATA_FILE", filepath.Join(t.TempDir(), "provider.db"))
	t.Setenv("HTTP_ADDR", public)
	t.Setenv("INTERNAL_ADDR", internal)
	ctx, stop := context.WithCancel(context.WithoutCancel(t.Context()))
	defer stop()
	done := make(chan int, 1)
	go func() { done <- provider.Run(ctx, []string{"provider", "serve"}, nil, io.Discard, io.Discard) }()

	plain := &http.Client{Timeout: 5 * time.Second}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		status, _, body, err := request(t, plain, http.MethodGet, "http://"+public+"/", nil)
		if err == nil {
			if status != http.StatusOK || !strings.Contains(body, "Provedor") {
				t.Errorf("the page is %d, %q", status, body)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}

	const reference = "/charges/by-reference/019b5170-0a00-7000-8000-000000000001"
	const charge = `{"reference":"019b5170-0a00-7000-8000-000000000001","amount_cents":1500}`
	const unknown = "/charges/by-reference/019b5170-0a00-7000-8000-000000000002"
	api := "https://" + internal + "/v1"
	worker, audit := client(t, ca, ca.Client, "core-worker-client"), client(t, ca, ca.Client, "audit-client")
	for name, tc := range map[string]struct {
		client            *http.Client
		method, url, body string
		status            int
		code              string
	}{
		"worker creates":               {worker, http.MethodPost, api + "/charges", charge, 200, ""},
		"worker reads one":             {worker, http.MethodGet, api + unknown, "", 404, "not_found"},
		"worker lists":                 {worker, http.MethodGet, api + "/charges?settled_from=2026-12-24T18:00:00Z", "", 200, ""},
		"audit creates":                {audit, http.MethodPost, api + "/charges", charge, 403, "forbidden"},
		"audit, unknown method":        {audit, http.MethodDelete, api + reference, "", 403, "forbidden"},
		"audit reads one":              {audit, http.MethodGet, api + unknown, "", 404, "not_found"},
		"audit lists":                  {audit, http.MethodGet, api + "/charges?settled_from=2026-12-24T18:00:00Z", "", 200, ""},
		"no date":                      {worker, http.MethodGet, api + "/charges", "", 400, "invalid_request"},
		"reference is not a UUID":      {worker, http.MethodGet, api + "/charges/by-reference/1", "", 400, "invalid_request"},
		"body is not JSON":             {worker, http.MethodPost, api + "/charges", "x", 400, "invalid_request"},
		"body too large":               {worker, http.MethodPost, api + "/charges", strings.TrimSuffix(charge, "}") + `,"x":"` + strings.Repeat("a", 64<<10) + `"}`, 400, "invalid_request"},
		"the page on the private port": {worker, http.MethodGet, "https://" + internal + "/", "", 404, "not_found"},
	} {
		t.Run(name, func(t *testing.T) {
			status, header, body, err := request(t, tc.client, tc.method, tc.url, strings.NewReader(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			if tc.status == http.StatusOK {
				if status != tc.status || header.Get("Content-Type") != "application/json" {
					t.Errorf("got %d, %v, %q", status, header, body)
				}
				return
			}
			var problem struct {
				Title, Code string
				Status      int
			}
			if err := json.Unmarshal([]byte(body), &problem); err != nil || status != tc.status || problem.Status != tc.status ||
				problem.Code != tc.code || problem.Title == "" || header.Get("Content-Type") != "application/problem+json" {
				t.Errorf("got %d, %v, %q; want %d %s", status, header, body, tc.status, tc.code)
			}
		})
	}
	other := newCA(t)
	for name, c := range map[string]*http.Client{
		"no certificate":                   client(t, ca, nil, ""),
		"another authority":                client(t, ca, other.Client, "core-worker-client"),
		"a client that is not on the list": client(t, ca, ca.Client, "risk-client"),
		"a server certificate":             client(t, ca, ca.Server, "core-worker-client"),
	} {
		t.Run(name, func(t *testing.T) {
			if status, _, _, err := request(t, c, http.MethodGet, api+reference, nil); err == nil || !strings.Contains(err.Error(), "tls") {
				t.Errorf("got %d, %v; want a TLS error", status, err)
			}
		})
	}
	t.Run("the private API on the public port", func(t *testing.T) {
		for _, path := range []string{"/v1/charges?settled_from=2026-12-24T18:00:00Z", "/v1" + reference} {
			if status, _, _, err := request(t, plain, http.MethodGet, "http://"+public+path, nil); err != nil || status != http.StatusNotFound {
				t.Errorf("%s: got %d, %v; want 404", path, status, err)
			}
		}
	})
	t.Run("a body that never ends", func(t *testing.T) {
		r, w := io.Pipe()
		defer func() { _ = w.Close() }()
		go func() { _, _ = io.Copy(w, bytes.NewBufferString(`{"reference":`)) }()
		if status, _, body, err := request(t, worker, http.MethodPost, api+"/charges", r); err != nil || status != http.StatusServiceUnavailable || !strings.Contains(body, "temporarily_unavailable") {
			t.Errorf("got %d, %q, %v; want 503", status, body, err)
		}
	})
	t.Run("a body that never ends, on the page", func(t *testing.T) {
		c, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", public)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close() }()
		_ = c.SetDeadline(time.Now().Add(13 * time.Second))
		if _, err := io.WriteString(c, "GET / HTTP/1.1\r\nHost: x\r\nContent-Length: 9\r\n\r\nabc"); err != nil {
			t.Fatal(err)
		}
		response, err := http.ReadResponse(bufio.NewReader(c), nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
	})
	stop()
	select {
	case code := <-done:
		if code != 0 {
			t.Errorf("exit code %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Error("did not stop")
	}
}
