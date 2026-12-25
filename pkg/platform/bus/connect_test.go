package bus

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nkeys"

	"flowbank/internal/natstest"
	"flowbank/internal/pki"
	"flowbank/pkg/platform/tlsconf"
)

func eventually(t *testing.T, limit time.Duration, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(limit); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not after %v", what, limit)
		}
	}
}

func TestConnectRefusesABadAddress(t *testing.T) {
	for _, value := range []string{"nats", "nats://nats:4222", "tls://", ":", "tls://user:hunter2@nats:4222", "tls://hunter2@nats:4222", "nats://user:hunter2@nats:x",
		"tls://a:4223,tls://user:hunter2@b:4223", "tls://a:4223/x,tls://user:hunter2@b:port", "tls://a:4223,tls://hunter2:4223", "tls://a:4223/user:hunter2@b"} {
		t.Setenv("NATS_URL", value)
		nc, _, err := Connect(t.Context(), "audit")
		if err == nil {
			nc.Close()
		}
		if err == nil || !strings.Contains(err.Error(), "NATS_URL") || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: got %v, want an error that names the variable, without the password", value, err)
		}
	}
	t.Setenv("RETRY_BASE", "user:hunter2@x")
	if _, err := RetryDelays(); err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("RETRY_BASE: got %v", err)
	}
}

func TestConnect(t *testing.T) {
	server := natstest.Start(t, "../../../deploy/nats/nats.conf")
	dir := t.TempDir()
	server.Secrets(t, dir)

	t.Run("each service with its key", func(t *testing.T) {
		for _, service := range []string{"core-worker", "audit", "risk", "nats-setup"} {
			nc, js, err := Connect(t.Context(), service)
			if err != nil {
				t.Fatal(err)
			}
			if js == nil || !nc.IsConnected() || !nc.TLSRequired() {
				t.Errorf("%s: connected = %v, TLS = %v", service, nc.IsConnected(), nc.TLSRequired())
			}
			nc.Close()
		}
	})

	t.Run("nobody else", func(t *testing.T) {
		secure, err := tlsconf.Client("")
		if err != nil {
			t.Fatal(err)
		}
		stranger, err := nkeys.CreateUser()
		if err != nil {
			t.Fatal(err)
		}
		strangerID, err := stranger.PublicKey()
		if err != nil {
			t.Fatal(err)
		}
		owner, err := os.ReadFile(filepath.Join(dir, "nkey_audit"))
		if err != nil {
			t.Fatal(err)
		}
		audit, err := nkeys.FromSeed(owner)
		if err != nil {
			t.Fatal(err)
		}
		auditID, err := audit.PublicKey()
		if err != nil {
			t.Fatal(err)
		}
		for name, tc := range map[string]struct {
			options []nats.Option
			want    error
		}{
			"anonymous":                   {[]nats.Option{nats.Secure(secure)}, nats.ErrAuthorization},
			"user and password":           {[]nats.Option{nats.Secure(secure), nats.UserInfo("audit", "audit")}, nats.ErrAuthorization},
			"unknown key":                 {[]nats.Option{nats.Secure(secure), nats.Nkey(strangerID, stranger.Sign)}, nats.ErrAuthorization},
			"known id, somebody's else's": {[]nats.Option{nats.Secure(secure), nats.Nkey(auditID, stranger.Sign)}, nats.ErrAuthorization},
		} {
			nc, err := nats.Connect("nats://"+server.Addr(), tc.options...)
			if !errors.Is(err, tc.want) {
				t.Errorf("%s: %v, want %v", name, err, tc.want)
			}
			nc.Close()
		}
		// O cliente em Go entra em TLS sempre que o servidor o exige; aqui, sem a autoridade, tem de falhar.
		if nc, err := nats.Connect("nats://"+server.Addr(), nats.Nkey(auditID, audit.Sign)); err == nil {
			t.Error("connected without trusting the local CA")
			nc.Close()
		}
	})

	t.Run("a server from another CA", func(t *testing.T) {
		ca, err := pki.NewCA()
		if err != nil {
			t.Fatal(err)
		}
		other := t.TempDir()
		seed, err := os.ReadFile(filepath.Join(dir, "nkey_audit"))
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(os.WriteFile(filepath.Join(other, "nkey_audit"), seed, 0o600),
			os.WriteFile(filepath.Join(other, "ca.crt"), ca.CertPEM, 0o600)); err != nil {
			t.Fatal(err)
		}
		t.Setenv("SECRETS_DIR", other)
		nc, _, err := Connect(t.Context(), "audit")
		if err != nil {
			t.Fatal(err)
		}
		defer nc.Close()
		if nc.IsConnected() {
			t.Error("connected to a server whose certificate is from another CA")
		}
	})

	t.Run("missing or invalid key", func(t *testing.T) {
		if _, _, err := Connect(t.Context(), "provider"); err == nil || !strings.Contains(err.Error(), "nkey_provider") {
			t.Errorf("got %v, want an error with the name of the secret", err)
		}
		const content = "not a seed"
		if err := os.WriteFile(filepath.Join(dir, "nkey_broken"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := Connect(t.Context(), "broken"); err == nil || !strings.Contains(err.Error(), "nkey_broken") || strings.Contains(err.Error(), content) {
			t.Errorf("got %v, want an error with the name and without the content", err)
		}
	})

	t.Run("cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, _, err := Connect(ctx, "audit"); !errors.Is(err, context.Canceled) {
			t.Errorf("got %v", err)
		}
	})

	t.Run("broker not up yet", func(t *testing.T) {
		server.Stop(t)
		begin := time.Now()
		nc, js, err := Connect(t.Context(), "risk")
		if err != nil {
			t.Fatal(err)
		}
		defer nc.Close()
		if nc.IsConnected() || time.Since(begin) > 5*time.Second {
			t.Fatalf("connected = %v after %v", nc.IsConnected(), time.Since(begin))
		}
		// Falha na hora, sem guardar para depois: quem publica é que sabe o que ainda falta.
		begin = time.Now()
		if _, err := js.Publish(t.Context(), "risk.alert.raised.v1", []byte("{}")); err == nil || time.Since(begin) > time.Second {
			t.Errorf("publishing without a broker: %v after %v", err, time.Since(begin))
		}
		server.Resume(t)
		eventually(t, 20*time.Second, "connected after the broker came up", nc.IsConnected)
	})
}

func TestRetryDelays(t *testing.T) {
	for value, want := range map[string][]time.Duration{
		"":     {2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 32 * time.Second, 64 * time.Second, 128 * time.Second},
		"50ms": {50 * time.Millisecond, 100 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond, 800 * time.Millisecond, 1600 * time.Millisecond, 3200 * time.Millisecond},
	} {
		t.Setenv("RETRY_BASE", value)
		if got, err := RetryDelays(); err != nil || !slices.Equal(got, want) {
			t.Errorf("RETRY_BASE=%q: %v, %v; want %v", value, got, err, want)
		}
	}
	for _, value := range []string{"2", "zero", "0s", "-1s", "1us"} {
		t.Setenv("RETRY_BASE", value)
		if got, err := RetryDelays(); err == nil || !strings.Contains(err.Error(), "RETRY_BASE") {
			t.Errorf("RETRY_BASE=%q: %v, %v; want an error with the name of the variable", value, got, err)
		}
	}
}
