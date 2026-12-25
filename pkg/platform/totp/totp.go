// Package totp calcula e confere códigos de uso único da RFC 6238: SHA-1, 30 s, 6 dígitos.
package totp

import (
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // é o algoritmo que os aplicativos autenticadores aceitam
	"crypto/subtle"
	"encoding/binary"
	"fmt"
	"time"
)

const period = 30 // segundos

// Code devolve o código do intervalo step, que é o tempo Unix dividido por 30.
func Code(secret []byte, step int64) string {
	mac := hmac.New(sha1.New, secret)
	_ = binary.Write(mac, binary.BigEndian, step) // escrever em um hash nunca falha
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(sum[offset:])&0x7fffffff%1_000_000)
}

// Match procura o código no intervalo de now, no anterior e no seguinte, sempre depois de lastStep.
// Quem chama grava o step devolvido como o último usado.
func Match(secret []byte, code string, now time.Time, lastStep int64) (step int64, ok bool) {
	current := now.Unix() / period
	for s := max(current-1, lastStep+1); s <= current+1; s++ {
		if subtle.ConstantTimeCompare([]byte(Code(secret, s)), []byte(code)) == 1 {
			return s, true
		}
	}
	return 0, false
}
