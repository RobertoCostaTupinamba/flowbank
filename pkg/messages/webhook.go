package messages

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"
	"time"
)

const signatureVersion = "v2a,"

// SignWebhook devolve uma assinatura para o cabeçalho webhook-signature, "v2a,<base64>". Para trocar de chave,
// o provedor manda uma de cada, separadas por espaço. O id não pode ter ponto, que é o separador.
func SignWebhook(key ed25519.PrivateKey, destination, id string, at time.Time, body []byte) string {
	return signatureVersion + base64.StdEncoding.EncodeToString(ed25519.Sign(key, digest(destination, id, at, body)))
}

// VerifyWebhook diz se alguma assinatura do cabeçalho é de alguma das chaves. Não confere a idade de at: isso
// é de quem recebe, que ao processar de novo a ignora.
func VerifyWebhook(keys []ed25519.PublicKey, destination, id string, at time.Time, body []byte, header string) bool {
	if strings.Contains(id, ".") { // a mesma assinatura valeria para outra divisão de id, hora e corpo
		return false
	}
	signed := digest(destination, id, at, body)
	for entry := range strings.FieldsSeq(header) {
		encoded, ok := strings.CutPrefix(entry, signatureVersion)
		if !ok {
			continue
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

// digest é o SHA-256 de "destino.id.timestamp.corpo", com o timestamp em segundos.
func digest(destination, id string, at time.Time, body []byte) []byte {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%s.%s.%d.", destination, id, at.Unix())
	_, _ = h.Write(body)
	return h.Sum(nil)
}
