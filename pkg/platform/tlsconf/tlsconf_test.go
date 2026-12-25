package tlsconf

import (
	"crypto/tls"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"flowbank/internal/pki"
)

func newCA(t *testing.T) *pki.CA {
	t.Helper()
	ca, err := pki.NewCA()
	if err != nil {
		t.Fatal(err)
	}
	return ca
}

func write(t *testing.T, dir, name string, content []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
		t.Fatal(err)
	}
}

type issuer func(name string) (cert, key []byte, err error)

func issue(t *testing.T, dir, name string, by issuer) {
	t.Helper()
	cert, key, err := by(name)
	if err != nil {
		t.Fatal(err)
	}
	write(t, dir, name+".crt", cert)
	write(t, dir, name+".key", key)
}

// exchange faz uma ida e volta de um byte. No TLS 1.3 o cliente só descobre a recusa ao ler.
func exchange(t *testing.T, server, client *tls.Config) (serverErr, clientErr error) {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	done := make(chan error, 1)
	go func() {
		raw, err := l.Accept()
		if err != nil {
			done <- err
			return
		}
		_ = raw.SetDeadline(time.Now().Add(5 * time.Second))
		c := tls.Server(raw, server)
		_, err = io.CopyN(c, c, 1)
		_ = c.Close()
		done <- err
	}()
	raw, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	_ = raw.SetDeadline(time.Now().Add(5 * time.Second))
	c := tls.Client(raw, client)
	if _, clientErr = c.Write([]byte("x")); clientErr == nil {
		_, clientErr = io.ReadFull(c, make([]byte, 1))
	}
	_ = c.Close()
	return <-done, clientErr
}

func client(t *testing.T, name, serverName string) *tls.Config {
	t.Helper()
	c, err := Client(name)
	if err != nil {
		t.Fatal(err)
	}
	c.ServerName = serverName
	return c
}

func server(t *testing.T, name string, clientNames ...string) *tls.Config {
	t.Helper()
	c, err := Server(name, clientNames...)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestMutualTLS(t *testing.T) {
	ca, stranger := newCA(t), newCA(t)
	ours, theirs := t.TempDir(), t.TempDir()
	write(t, ours, "ca.crt", ca.CertPEM)
	issue(t, ours, "provider", ca.Server)
	issue(t, ours, "core-worker", ca.Server)
	issue(t, ours, "core-worker-client", ca.Client)
	issue(t, ours, "audit-client", ca.Client)
	issue(t, ours, "risk-client", ca.Client)
	// Mesmos nomes e a CA certa para conferir o servidor, mas certificado de cliente emitido por outra.
	write(t, theirs, "ca.crt", ca.CertPEM)
	issue(t, theirs, "core-worker-client", stranger.Client)

	t.Setenv("SECRETS_DIR", ours)
	provider := server(t, "provider", "core-worker-client", "audit-client")

	for _, tc := range []struct {
		name, dir, client string
		want              bool
	}{
		{"first allowed name", ours, "core-worker-client", true},
		{"second allowed name", ours, "audit-client", true},
		{"no certificate", ours, "", false},
		{"certificate from another CA", theirs, "core-worker-client", false},
		{"name outside the list", ours, "risk-client", false},
		{"server certificate used as client", ours, "core-worker", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("SECRETS_DIR", tc.dir)
			c := client(t, tc.client, "provider")
			if tc.dir == theirs || tc.client == "core-worker" {
				// O Go omite um certificado que o servidor não pediria; um atacante o mandaria assim mesmo.
				cert, err := tls.LoadX509KeyPair(filepath.Join(tc.dir, tc.client+".crt"), filepath.Join(tc.dir, tc.client+".key"))
				if err != nil {
					t.Fatal(err)
				}
				c.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return &cert, nil }
			}
			serverErr, clientErr := exchange(t, provider, c)
			if accepted := serverErr == nil && clientErr == nil; accepted != tc.want {
				t.Fatalf("accepted = %v, want %v (server: %v, client: %v)", accepted, tc.want, serverErr, clientErr)
			}
			if !tc.want && serverErr == nil {
				t.Fatal("the refusal did not come from the server")
			}
		})
	}
}

// Uma sessão retomada pula parte do handshake, mas não pode pular a lista de nomes.
func TestResumedSessionStillChecksTheName(t *testing.T) {
	ca, dir := newCA(t), t.TempDir()
	t.Setenv("SECRETS_DIR", dir)
	write(t, dir, "ca.crt", ca.CertPEM)
	issue(t, dir, "provider", ca.Server)
	issue(t, dir, "audit-client", ca.Client)
	allowed, denied := server(t, "provider", "audit-client"), server(t, "provider", "core-worker-client")
	key := [32]byte{1}
	allowed.SetSessionTicketKeys([][32]byte{key})
	denied.SetSessionTicketKeys([][32]byte{key})
	c := client(t, "audit-client", "provider")
	c.ClientSessionCache = tls.NewLRUClientSessionCache(1)
	if serverErr, clientErr := exchange(t, allowed, c); serverErr != nil || clientErr != nil {
		t.Fatal(serverErr, clientErr)
	}
	if serverErr, _ := exchange(t, denied, c); serverErr == nil {
		t.Fatal("the resumed session was accepted outside the list")
	}
}

func TestServerWithoutClientNames(t *testing.T) {
	ca, stranger, dir, other := newCA(t), newCA(t), t.TempDir(), t.TempDir()
	write(t, dir, "ca.crt", ca.CertPEM)
	issue(t, dir, "nats", ca.Server)
	write(t, other, "ca.crt", stranger.CertPEM)
	t.Setenv("SECRETS_DIR", dir)
	srv := server(t, "nats")

	if serverErr, clientErr := exchange(t, srv, client(t, "", "nats")); serverErr != nil || clientErr != nil {
		t.Errorf("client without certificate: %v, %v", serverErr, clientErr)
	}
	if _, clientErr := exchange(t, srv, client(t, "", "postgres-core")); clientErr == nil {
		t.Error("the client accepted a server with another name")
	}
	old := client(t, "", "nats")
	old.MinVersion, old.MaxVersion = tls.VersionTLS12, tls.VersionTLS12
	if serverErr, _ := exchange(t, srv, old); serverErr == nil {
		t.Error("the server accepted TLS 1.2")
	}
	t.Setenv("SECRETS_DIR", other)
	if _, clientErr := exchange(t, srv, client(t, "", "nats")); clientErr == nil {
		t.Error("the client accepted a server from another CA")
	}
}

func TestMissingOrInvalidFiles(t *testing.T) {
	ca, dir := newCA(t), t.TempDir()
	t.Setenv("SECRETS_DIR", dir)
	if _, err := Client(""); err == nil {
		t.Error("client without ca.crt")
	}
	write(t, dir, "ca.crt", []byte("not a certificate"))
	if _, err := Client(""); err == nil {
		t.Error("client with an invalid ca.crt")
	}
	write(t, dir, "ca.crt", ca.CertPEM)
	if _, err := Client("audit-client"); err == nil {
		t.Error("client without its certificate")
	}
	if _, err := Server("nats"); err == nil {
		t.Error("server without its certificate")
	}
	issue(t, dir, "nats", ca.Server)
	issue(t, dir, "provider", ca.Server)
	key, err := os.ReadFile(filepath.Join(dir, "provider.key"))
	if err != nil {
		t.Fatal(err)
	}
	write(t, dir, "nats.key", key)
	if _, err := Server("nats"); err == nil {
		t.Error("server with the key of another certificate")
	}
}
