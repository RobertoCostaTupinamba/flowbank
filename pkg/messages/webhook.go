package messages

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"
	"time"
)

const (
	signatureVersion = "v2a,"
	maxSignatures    = 10 // uma por chave em uso basta; sem limite, um cabeçalho grande gastaria CPU à vontade
)

// SignWebhook devolve uma assinatura para o cabeçalho webhook-signature, "v2a,<base64>". Para trocar de chave,
// o provedor manda uma de cada, separadas por espaço. O destino e o id não podem ter ponto, que é o separador:
// com um, devolve "", que ninguém aceita.
func SignWebhook(key ed25519.PrivateKey, destination, id string, at time.Time, body []byte) string {
	if ambiguous(destination, id) {
		return ""
	}
	return signatureVersion + base64.StdEncoding.EncodeToString(ed25519.Sign(key, digest(destination, id, at, body)))
}

// VerifyWebhook diz se alguma assinatura do cabeçalho é de alguma das chaves. Não confere a idade de at: isso
// é de quem recebe, que ao processar de novo a ignora. Só olha as 10 primeiras.
func VerifyWebhook(keys []ed25519.PublicKey, destination, id string, at time.Time, body []byte, header string) bool {
	if ambiguous(destination, id) {
		return false
	}
	signed := digest(destination, id, at, body)
	seen := 0
	for entry := range strings.FieldsSeq(header) {
		encoded, ok := strings.CutPrefix(entry, signatureVersion)
		if !ok {
			continue
		}
		if seen++; seen > maxSignatures {
			return false
		}
		signature, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			continue
		}
		for _, key := range keys {
			if ed25519.Verify(key, signed, signature) {
				return true
			}
		}
	}
	return false
}

// ambiguous diz se a mesma assinatura valeria para outra divisão de destino, id, hora e corpo.
func ambiguous(destination, id string) bool { return strings.Contains(destination+id, ".") }

// digest é o SHA-256 de "destino.id.timestamp.corpo", com o timestamp em segundos.
func digest(destination, id string, at time.Time, body []byte) []byte {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%s.%s.%d.", destination, id, at.Unix())
	_, _ = h.Write(body)
	return h.Sum(nil)
}
