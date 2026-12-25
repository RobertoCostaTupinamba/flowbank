// Package tlsconf monta a configuração de TLS entre os serviços a partir dos segredos ca.crt, <nome>.crt e <nome>.key.
package tlsconf

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"slices"

	"flowbank/pkg/platform/secrets"
)

// Server usa o certificado name. Com clientNames, exige do cliente um certificado da CA local cujo CommonName
// seja um deles; o tratador o encontra em r.TLS.PeerCertificates[0].Subject.CommonName.
func Server(name string, clientNames ...string) (*tls.Config, error) {
	cert, err := certificate(name)
	if err != nil {
		return nil, err
	}
	c := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	if len(clientNames) == 0 {
		return c, nil
	}
	if c.ClientCAs, err = localCA(); err != nil {
		return nil, err
	}
	c.ClientAuth = tls.RequireAndVerifyClientCert
	// VerifyPeerCertificate não serve: não é chamada quando a sessão é retomada.
	c.VerifyConnection = func(s tls.ConnectionState) error {
		if got := s.PeerCertificates[0].Subject.CommonName; !slices.Contains(clientNames, got) {
			return fmt.Errorf("certificado de cliente %q não é aceito por %s", got, name)
		}
		return nil
	}
	return c, nil
}

// Client confia só na CA local. Com name, apresenta esse certificado; vazio, nenhum. Quem conecta por conta
// própria, sem net/http nem outro cliente que o faça, preenche ServerName com o nome do servidor.
func Client(name string) (*tls.Config, error) {
	pool, err := localCA()
	if err != nil {
		return nil, err
	}
	c := &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: pool}
	if name != "" {
		cert, err := certificate(name)
		if err != nil {
			return nil, err
		}
		c.Certificates = []tls.Certificate{cert}
	}
	return c, nil
}

func localCA() (*x509.CertPool, error) {
	pem, err := secrets.Read("ca.crt")
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, errors.New("ca.crt: nenhum certificado no arquivo")
	}
	return pool, nil
}

func certificate(name string) (tls.Certificate, error) {
	cert, err := secrets.Read(name + ".crt")
	if err != nil {
		return tls.Certificate{}, err
	}
	key, err := secrets.Read(name + ".key")
	if err != nil {
		return tls.Certificate{}, err
	}
	pair, err := tls.X509KeyPair(cert, key)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("certificado %s: %w", name, err)
	}
	return pair, nil
}
