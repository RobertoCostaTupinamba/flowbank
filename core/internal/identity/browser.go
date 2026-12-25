package identity

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"flowbank/core/internal/session"
)

const browserLife = 30 * 24 * time.Hour

// browserCookie diz que esta conta já entrou neste navegador, e só isenta do limite de login por IP. O formato está em
// "Navegador conhecido", em docs/architecture/seguranca.md.
func (a accounts) browserCookie(id uuid.UUID, epoch int32) *http.Cookie {
	parts := []string{"v1", id.String(), strconv.Itoa(int(epoch)), strconv.FormatInt(time.Now().Unix(), 10)}
	return &http.Cookie{Name: "flowbank_" + a.audience + "_browser", Value: strings.Join(append(parts, a.signBrowser(parts)), "."), //nolint:gosec // Secure vem da configuração
		Path: "/v1/sessions", MaxAge: int(browserLife / time.Second), HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: session.SecureCookies()}
}

// knownBrowser diz se value vale para acc. Compara a assinatura do texto recebido antes de interpretar qualquer parte.
func (a accounts) knownBrowser(value string, acc account, now time.Time) bool {
	parts := strings.Split(value, ".")
	if len(parts) != 5 || parts[0] != "v1" || !hmac.Equal([]byte(a.signBrowser(parts[:4])), []byte(parts[4])) {
		return false
	}
	issued, err := strconv.ParseInt(parts[3], 10, 64)
	age := now.Sub(time.Unix(issued, 0))
	return err == nil && parts[1] == acc.id.String() && parts[2] == strconv.Itoa(int(acc.epoch)) && age >= 0 && age < browserLife
}

// signBrowser assina id, contador e emissão, as três partes depois da versão.
func (a accounts) signBrowser(parts []string) string {
	mac := hmac.New(sha256.New, a.browserKey)
	mac.Write([]byte("flowbank-browser-v1\n" + a.audience + "\n" + strings.Join(parts[1:], "\n")))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
