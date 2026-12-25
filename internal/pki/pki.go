// Package pki emite a autoridade certificadora local e os certificados dela. Só make secrets e os testes o usam.
package pki

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"time"
)

// Local e trocado à mão: um prazo curto só derrubaria o sistema sem aviso.
const validYears = 10

// CA é uma autoridade certificadora com a chave em memória.
type CA struct {
	CertPEM, KeyPEM []byte

	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

// NewCA cria uma autoridade nova, que só emite certificados finais.
func NewCA() (*CA, error) {
	ca := &CA{}
	var err error
	if ca.key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader); err != nil {
		return nil, err
	}
	ca.cert = &x509.Certificate{
		Subject:               pkix.Name{CommonName: "FlowBank local CA"},
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}
	if ca.CertPEM, ca.KeyPEM, err = ca.sign(ca.cert, ca.key); err != nil {
		return nil, err
	}
	block, _ := pem.Decode(ca.CertPEM)
	ca.cert, err = x509.ParseCertificate(block.Bytes)
	return ca, err
}

// Server emite o certificado do servidor que responde pelo nome DNS name. Não serve como cliente.
func (ca *CA) Server(name string) (certPEM, keyPEM []byte, err error) {
	return ca.leaf(&x509.Certificate{DNSNames: []string{name}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}, name)
}

// Client emite o certificado do cliente name, que vai no CommonName. Não serve como servidor.
func (ca *CA) Client(name string) (certPEM, keyPEM []byte, err error) {
	return ca.leaf(&x509.Certificate{ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}, name)
}

func (ca *CA) leaf(template *x509.Certificate, name string) (certPEM, keyPEM []byte, err error) {
	template.Subject = pkix.Name{CommonName: name}
	template.KeyUsage = x509.KeyUsageDigitalSignature
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	return ca.sign(template, key)
}

// sign completa o prazo e assina; o número de série é sorteado pelo x509.
func (ca *CA) sign(template *x509.Certificate, key *ecdsa.PrivateKey) (certPEM, keyPEM []byte, err error) {
	now := time.Now()
	template.NotBefore = now.Add(-time.Hour) // o relógio da máquina virtual do Docker pode estar atrasado
	template.NotAfter = now.AddDate(validYears, 0, 0)
	der, err := x509.CreateCertificate(rand.Reader, template, ca.cert, key.Public(), ca.key)
	if err != nil {
		return nil, nil, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), nil
}
