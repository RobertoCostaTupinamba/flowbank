// Package credential calcula hash de senha, cifra segredos de segundo fator e gera códigos de recuperação.
package credential

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"

	"github.com/google/uuid"
	"golang.org/x/crypto/argon2"
)

const (
	memoryKiB  = 19 * 1024
	passes     = 2
	threads    = 1
	saltSize   = 16
	digestSize = 32
)

var (
	// slots limita os cálculos simultâneos, e com eles a memória, em todo o processo.
	slots = make(chan struct{}, 4)

	prefix = fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$", argon2.Version, memoryKiB, passes, threads)
	b64    = base64.RawStdEncoding.Strict()

	errNoSlot        = errors.New("credential: sem vaga de cálculo")
	errMalformedHash = errors.New("credential: hash de senha fora do formato")
)

// Slot é uma das 4 vagas de cálculo de senha do processo. O login pega a vaga, conta a tentativa e só então
// confere a senha: contar quem ainda está na fila recusa pessoas com a senha certa.
//
// Só AcquireSlot dá uma vaga; um Slot zerado não calcula. Um Slot faz um cálculo por vez.
type Slot struct {
	mu   sync.Mutex // seguro durante o cálculo
	held bool
}

// AcquireSlot espera uma vaga e devolve o erro do contexto se ele terminar antes.
func AcquireSlot(ctx context.Context) (*Slot, error) {
	if err := ctx.Err(); err != nil { // com vaga livre e contexto encerrado, o select escolheria ao acaso
		return nil, err
	}
	select {
	case slots <- struct{}{}:
		return &Slot{held: true}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Release espera o cálculo em andamento, se houver, e devolve a vaga. Repetir não tem efeito.
func (s *Slot) Release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held {
		s.held = false
		<-slots
	}
}

// Hash calcula o Argon2id da senha, no formato $argon2id$v=19$m=...,t=...,p=...$sal$resumo.
func (s *Slot) Hash(password string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.held {
		return "", errNoSlot
	}
	salt := make([]byte, saltSize)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	return prefix + b64.EncodeToString(salt) + "$" + b64.EncodeToString(digest(password, salt)), nil
}

// Verify confere a senha. Um hash fora do formato ou com outros parâmetros é erro, não senha errada:
// aceitar os parâmetros que vierem do banco deixaria uma linha adulterada escolher a memória gasta. O erro custa
// o mesmo cálculo que uma senha errada. Para um e-mail sem conta, chame com hash vazio e responda igual.
func (s *Slot) Verify(hash, password string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.held {
		return false, errNoSlot
	}
	salt, want, ok := parse(hash)
	if !ok {
		digest(password, make([]byte, saltSize))
		return false, errMalformedHash
	}
	return subtle.ConstantTimeCompare(digest(password, salt), want) == 1, nil
}

func parse(hash string) (salt, want []byte, ok bool) {
	rest, known := strings.CutPrefix(hash, prefix)
	saltText, wantText, _ := strings.Cut(rest, "$")
	salt, saltErr := b64.DecodeString(saltText)
	want, wantErr := b64.DecodeString(wantText)
	return salt, want, known && saltErr == nil && wantErr == nil && len(salt) == saltSize && len(want) == digestSize
}

func digest(password string, salt []byte) []byte {
	p := []byte(password)
	defer clear(p) // a string original é de quem chama e o Go não permite apagá-la
	return argon2.IDKey(p, salt, passes, memoryKiB, threads, digestSize)
}

// SealTOTP cifra o segredo com AES-256-GCM. O id entra como dado associado: copiado para outra conta, não abre.
func SealTOTP(key []byte, userID uuid.UUID, secret []byte) ([]byte, error) {
	aead, err := newAEAD(key)
	if err != nil {
		return nil, err
	}
	return aead.Seal(nil, nil, secret, userID[:]), nil //nolint:gosec // o nonce nil é exigido: a cifra o sorteia
}

// OpenTOTP decifra o que SealTOTP cifrou para a mesma pessoa.
func OpenTOTP(key []byte, userID uuid.UUID, sealed []byte) ([]byte, error) {
	aead, err := newAEAD(key)
	if err != nil {
		return nil, err
	}
	secret, err := aead.Open(nil, nil, sealed, userID[:])
	if err != nil {
		return nil, errors.New("credential: segredo do segundo fator não abre com esta chave e esta pessoa")
	}
	return secret, nil
}

// newAEAD sorteia um nonce por cifra e o guarda no começo do resultado.
func newAEAD(key []byte) (cipher.AEAD, error) {
	if len(key) != 32 { // com 16 ou 24 bytes, o aes.NewCipher aceitaria e a cifra seria outra
		return nil, fmt.Errorf("credential: chave com %d bytes em vez de 32", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

// NewTOTP sorteia o segredo de 160 bits de um segundo fator. text é ele como se digita no aplicativo, e uri, o conteúdo
// do QR code.
func NewTOTP(email string) (secret []byte, text, uri string) {
	secret = make([]byte, 20)
	_, _ = rand.Read(secret) // nunca falha desde o Go 1.24
	text = base32.StdEncoding.EncodeToString(secret)
	address := url.URL{Scheme: "otpauth", Host: "totp", Path: "/FlowBank:" + email,
		RawQuery: url.Values{"issuer": {"FlowBank"}, "secret": {text}}.Encode()}
	return secret, text, address.String()
}

// NewRecoveryCodes sorteia 10 códigos de 80 bits, com 16 letras cada, e o SHA-256 do texto de cada um.
// SHA-256 basta porque o código é aleatório: não há dicionário a tentar, como em uma senha.
func NewRecoveryCodes() (codes [10]string, hashes [10][]byte, err error) {
	raw := make([]byte, 10)
	defer clear(raw)
	for i := range codes {
		if _, err := rand.Read(raw); err != nil {
			return [10]string{}, [10][]byte{}, err
		}
		codes[i] = base32.StdEncoding.EncodeToString(raw)
		sum := sha256.Sum256([]byte(codes[i]))
		hashes[i] = sum[:]
	}
	return codes, hashes, nil
}
