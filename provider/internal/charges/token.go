package charges

import (
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"

	"github.com/google/uuid"

	"flowbank/pkg/platform/secrets"
)

// Keys lê as chaves de webhook. Durante uma troca o arquivo tem duas: a primeira calcula os endereços, e todas assinam.
// O erro não repete nada do arquivo.
func Keys() ([]ed25519.PrivateKey, error) {
	rest, err := secrets.Read("webhook.key")
	if err != nil {
		return nil, err
	}
	invalid := errors.New(`segredo "webhook.key": use uma ou mais chaves Ed25519 em PKCS #8, em PEM`)
	var keys []ed25519.PrivateKey
	for block, after := pem.Decode(rest); block != nil; block, after = pem.Decode(after) {
		parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		key, ok := parsed.(ed25519.PrivateKey)
		if err != nil || !ok {
			return nil, invalid
		}
		keys = append(keys, key)
	}
	if len(keys) == 0 {
		return nil, invalid
	}
	return keys, nil
}

// Token é o do endereço da página de pagamento: calculado, para que repetir o pedido devolva o mesmo (ADR 022).
func Token(key ed25519.PrivateKey, reference uuid.UUID) string {
	out, err := hkdf.Key(sha256.New, key.Seed(), nil, "flowbank-payment-page-v1\n"+reference.String(), sha256.Size)
	if err != nil {
		panic(err) // só com um tamanho de saída que o HKDF não dá
	}
	return base64.RawURLEncoding.EncodeToString(out)
}

func tokenHash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}
