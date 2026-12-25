package messages

import (
	"bytes"
	"crypto/ed25519"
	"strings"
	"testing"
	"time"
)

const (
	destination = "flowbank-local"
	webhookID   = "msg_01HZX4T9"
	body        = `{"type":"charge.paid","timestamp":"2026-12-24T18:00:00Z","data":{"charge_id":"ch_01","reference":"019b5170-0a00-7000-8000-000000000001","amount_cents":1500}}`
	// Calculada fora do Go, pelo módulo crypto do Node, com a chave cuja semente são os bytes de 01 a 20.
	signature = "v2a,jG9XrgKi8/6DwZbk5op65gSTVas9CA7yPoBeh5IMnVYRtXkSdc5REcQAr8r/9tks3xfu7PWmrwKn0oIYKUVgDg=="
)

var at = time.Unix(1798135200, 0)

func key(first byte) ed25519.PrivateKey {
	seed := make([]byte, ed25519.SeedSize)
	for i := range seed {
		seed[i] = first + byte(i)
	}
	return ed25519.NewKeyFromSeed(seed)
}

func public(keys ...ed25519.PrivateKey) (out []ed25519.PublicKey) {
	for _, k := range keys {
		out = append(out, k.Public().(ed25519.PublicKey)) //nolint:errcheck // o tipo é garantido pelo ed25519
	}
	return out
}

func TestSignWebhook(t *testing.T) {
	if got := SignWebhook(key(1), destination, webhookID, at, []byte(body)); got != signature {
		t.Errorf("got  %s\nwant %s", got, signature)
	}
}

func TestVerifyWebhook(t *testing.T) {
	current, old, stranger := key(1), key(2), key(3)
	byOld := SignWebhook(old, destination, webhookID, at, []byte(body))
	byStranger := SignWebhook(stranger, destination, webhookID, at, []byte(body))
	for _, tc := range []struct {
		name            string
		keys            []ed25519.PublicKey
		destination, id string
		at              time.Time
		body, header    string
		want            bool
	}{
		{"as signed", public(current), destination, webhookID, at, body, signature, true},
		{"the header only carries seconds", public(current), destination, webhookID, at.Add(999 * time.Millisecond), body, signature, true},
		{"another body", public(current), destination, webhookID, at, strings.Replace(body, "1500", "1501", 1), signature, false},
		{"another id", public(current), destination, "msg_01HZX4T8", at, body, signature, false},
		{"another time", public(current), destination, webhookID, at.Add(time.Second), body, signature, false},
		{"another destination", public(current), "flowbank-other", webhookID, at, body, signature, false},
		{"second of two keys", public(old, current), destination, webhookID, at, body, signature, true},
		{"first of two keys", public(current, old), destination, webhookID, at, body, signature, true},
		{"several signatures, one known", public(current), destination, webhookID, at, body, byStranger + " " + signature, true},
		{"both sides changing keys", public(current, old), destination, webhookID, at, body, byStranger + " " + byOld, true},
		{"only a stranger", public(current, old), destination, webhookID, at, body, byStranger, false},
		{"no key", nil, destination, webhookID, at, body, signature, false},
		{"empty header", public(current), destination, webhookID, at, body, "", false},
		{"other versions are skipped", public(current), destination, webhookID, at, body, "v1,AAAA v3x " + signature, true},
		{"right value, wrong version", public(current), destination, webhookID, at, body, strings.Replace(signature, "v2a", "v1a", 1), false},
		{"not base64", public(current), destination, webhookID, at, body, "v2a,***", false},
		{"short signature", public(current), destination, webhookID, at, body, "v2a,AAAA", false},
		{"tenth signature", public(current), destination, webhookID, at, body, strings.Repeat(byStranger+" ", 9) + signature, true},
		{"after ten signatures", public(current), destination, webhookID, at, body, strings.Repeat(byStranger+" ", 10) + signature, false},
		{"a short one also counts", public(current), destination, webhookID, at, body, strings.Repeat("v2a,AAAA ", 10) + signature, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := VerifyWebhook(tc.keys, tc.destination, tc.id, tc.at, []byte(tc.body), tc.header); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// O ponto separa os campos: sem recusá-lo no id e no destino, a mesma assinatura valeria para outra divisão deles.
func TestWebhookFieldsCannotSlide(t *testing.T) {
	signed := SignWebhook(key(1), destination, "msg", time.Unix(5, 0), []byte("6."+body))
	if !VerifyWebhook(public(key(1)), destination, "msg", time.Unix(5, 0), []byte("6."+body), signed) {
		t.Fatal("the original was refused")
	}
	if VerifyWebhook(public(key(1)), destination, "msg.5", time.Unix(6, 0), []byte(body), signed) {
		t.Error("the same signature was accepted for another id, time and body")
	}

	signed = SignWebhook(key(1), "a", "b", time.Unix(5, 0), []byte("6."+body)) // "a.b.5.6.{…}"
	if VerifyWebhook(public(key(1)), "a.b", "5", time.Unix(6, 0), []byte(body), signed) {
		t.Error("the same signature was accepted for another destination, id, time and body")
	}
	for _, f := range [][2]string{{"a.b", "5"}, {"a", "b.5"}} {
		if got := SignWebhook(key(1), f[0], f[1], at, []byte(body)); got != "" {
			t.Errorf("signed %q: %s", f, got)
		}
	}
}

func TestVerifyDoesNotChangeTheBody(t *testing.T) {
	b := []byte(body)
	VerifyWebhook(public(key(1)), destination, webhookID, at, b, signature)
	if !bytes.Equal(b, []byte(body)) {
		t.Error("the body changed")
	}
}
