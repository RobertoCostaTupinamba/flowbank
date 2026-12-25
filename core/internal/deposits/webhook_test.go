package deposits_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"flowbank/core/internal/coretest"
	"flowbank/core/internal/deposits"
	"flowbank/pkg/messages"
	"flowbank/pkg/platform/secrets"
	"flowbank/pkg/testkit"
)

func paid(reference uuid.UUID, cents int64) coretest.Webhook {
	return coretest.Webhook{ID: "msg_" + rand.Text(), Type: "charge.paid", At: time.Now(), ChargeID: "ch_1", Reference: reference, AmountCents: cents}
}

// Os laços ficam parados: aqui só se recebe.
func TestWebhook(t *testing.T) {
	reader := metric.NewManualReader()
	otel.SetMeterProvider(metric.NewMeterProvider(metric.WithReader(reader)))
	w := start(t)
	count := func() string { return w.text(t, "SELECT count(*)::text FROM webhook_inbox") }

	t.Run("stored as it came", func(t *testing.T) {
		body := "{ \"type\":\"charge.paid\",\t\"data\" : {\"reference\":\"" + uuid.NewString() + "\",\"amount_cents\":7,\"new\":\"é\"} }\n"
		for name, age := range map[string]time.Duration{"now": 0, "almost too old": 4*time.Minute + 50*time.Second, "from the near future": -4*time.Minute - 50*time.Second} {
			sent := w.provider.Sign(coretest.Webhook{ID: "msg_" + rand.Text(), Body: []byte(body), SignedAt: time.Now().Add(-age)})
			w.send(t, sent)
			again := sent
			again.SignedAt, again.Signature = time.Now(), "" // o provedor assina de novo a cada tentativa
			w.send(t, again)
			var stored []byte
			var at time.Time
			var signature, status string
			must(t, w.pg.Owner.QueryRow(t.Context(), "SELECT body, signed_at, signature, status FROM webhook_inbox WHERE webhook_id = $1", sent.ID).
				Scan(&stored, &at, &signature, &status))
			if string(stored) != body || at.Unix() != sent.SignedAt.Unix() || signature != sent.Signature || status != "pending" {
				t.Errorf("%s: stored %q at %v, %s, %s", name, stored, at, signature, status)
			}
		}
		if got := count(); got != "3" {
			t.Errorf("%s webhooks, want 3", got)
		}
	})

	t.Run("refused", func(t *testing.T) {
		before := count()
		_, stranger, err := ed25519.GenerateKey(rand.Reader)
		must(t, err)
		signed := w.provider.Sign(paid(uuid.New(), 1500))
		forge := func(change func(*coretest.Webhook)) coretest.Webhook { c := signed; change(&c); return c }
		for name, tc := range map[string]struct {
			webhook coretest.Webhook
			status  int
		}{
			"other key": {forge(func(c *coretest.Webhook) {
				c.Signature = messages.SignWebhook(stranger, coretest.WebhookDestination, c.ID, c.SignedAt, c.Body)
			}), 401},
			"other destination": {forge(func(c *coretest.Webhook) {
				c.Signature = messages.SignWebhook(w.provider.WebhookKey, "outro", c.ID, c.SignedAt, c.Body)
			}), 401},
			"other body":       {forge(func(c *coretest.Webhook) { c.Body = bytes.Replace(c.Body, []byte("1500"), []byte("9500"), 1) }), 401},
			"other id":         {forge(func(c *coretest.Webhook) { c.ID = "msg_other" }), 401},
			"other time":       {forge(func(c *coretest.Webhook) { c.SignedAt = c.SignedAt.Add(-time.Minute) }), 401},
			"too old":          {w.provider.Sign(forge(func(c *coretest.Webhook) { c.SignedAt, c.Signature = time.Now().Add(-5*time.Minute-2*time.Second), "" })), 400},
			"from the future":  {w.provider.Sign(forge(func(c *coretest.Webhook) { c.SignedAt, c.Signature = time.Now().Add(5*time.Minute+5*time.Second), "" })), 400},
			"no id":            {forge(func(c *coretest.Webhook) { c.ID = "" }), 400},
			"not JSON":         {w.provider.Sign(coretest.Webhook{ID: "msg_1", Body: []byte("charge.paid")}), 400},
			"no reference":     {w.provider.Sign(paid(uuid.Nil, 1500)), 400},
			"no amount":        {w.provider.Sign(paid(uuid.New(), 0)), 400},
			"fraction of cent": {w.provider.Sign(coretest.Webhook{ID: "msg_1", Body: []byte(`{"type":"charge.paid","data":{"reference":"` + uuid.NewString() + `","amount_cents":1.5}}`)}), 400},
			"too large":        {w.provider.Sign(coretest.Webhook{ID: "msg_1", Body: append(bytes.Repeat([]byte(" "), 16<<10-1), "{}"...)}), 400},
		} {
			if status, err := w.provider.Send(t, w.addr, tc.webhook); err != nil || status != tc.status {
				t.Errorf("%s: got %d, %v; want %d", name, status, err, tc.status)
			}
		}
		if after := count(); after != before {
			t.Errorf("%s webhooks stored, want %s", after, before)
		}
		var got metricdata.ResourceMetrics
		must(t, reader.Collect(t.Context(), &got))
		rejected := int64(0)
		for _, scope := range got.ScopeMetrics {
			for _, m := range scope.Metrics {
				if sum, ok := m.Data.(metricdata.Sum[int64]); ok && m.Name == "flowbank.webhooks.rejected" {
					rejected = sum.DataPoints[0].Value
				}
			}
		}
		if rejected != 5 {
			t.Errorf("%d webhooks counted as rejected, want the 5 with a wrong signature", rejected)
		}
	})

	t.Run("answers", func(t *testing.T) {
		webhook, err := deposits.WebhookHandler(w.worker)
		must(t, err)
		const path = "/webhooks/provider"
		signed := w.provider.Sign(paid(uuid.New(), 1500))
		for name, tc := range map[string]struct {
			method, path, without, code string
			status                      int
		}{
			"no id":        {http.MethodPost, path, "Webhook-Id", "invalid_request", 400},
			"no time":      {http.MethodPost, path, "Webhook-Timestamp", "invalid_request", 400},
			"no signature": {http.MethodPost, path, "Webhook-Signature", "invalid_request", 400},
			"other method": {http.MethodGet, path, "", "not_found", 404},
			"other path":   {http.MethodPost, path + "/x", "", "not_found", 404},
		} {
			r := httptest.NewRequestWithContext(t.Context(), tc.method, tc.path, bytes.NewReader(signed.Body))
			r.Header.Set("Webhook-Id", signed.ID)
			r.Header.Set("Webhook-Timestamp", strconv.FormatInt(signed.SignedAt.Unix(), 10))
			r.Header.Set("Webhook-Signature", signed.Signature)
			r.Header.Del(tc.without)
			recorder := httptest.NewRecorder()
			webhook.ServeHTTP(recorder, r)
			var body struct{ Code string }
			if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil || recorder.Code != tc.status || body.Code != tc.code ||
				recorder.Header().Get("Content-Type") != "application/problem+json" {
				t.Errorf("%s: got %d %v %q, want %d %s", name, recorder.Code, recorder.Header(), recorder.Body, tc.status, tc.code)
			}
		}
	})

	t.Run("not stored, not confirmed", func(t *testing.T) {
		w.exec(t, "REVOKE INSERT (webhook_id, body, signed_at, signature) ON webhook_inbox FROM core_worker")
		defer w.exec(t, "GRANT INSERT (webhook_id, body, signed_at, signature) ON webhook_inbox TO core_worker")
		if status, err := w.provider.Send(t, w.addr, paid(uuid.New(), 1)); err != nil || status < 500 {
			t.Errorf("got %d, %v; want the provider to try again", status, err)
		}
	})
}

// Durante a troca da chave, webhook.pub tem as duas.
func TestWebhookKeys(t *testing.T) {
	provider := coretest.FakeProvider(t)
	pg := testkit.Postgres(t, "core")
	pg.Secrets(t)
	current, err := secrets.Read("webhook.pub")
	must(t, err)
	public, next, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	der, err := x509.MarshalPKIXPublicKey(public)
	must(t, err)
	testkit.AddSecrets(t, map[string][]byte{"webhook.pub": append(current, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})...)})
	webhook, err := deposits.WebhookHandler(pg.Owner)
	must(t, err)
	for name, key := range map[string]ed25519.PrivateKey{"the old key": provider.WebhookKey, "the new key": next} {
		signed := paid(uuid.New(), 1)
		signed.Signature = "v2a,x"
		signed = provider.Sign(signed)
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/webhooks/provider", bytes.NewReader(signed.Body))
		r.Header.Set("Webhook-Id", signed.ID)
		r.Header.Set("Webhook-Timestamp", strconv.FormatInt(signed.SignedAt.Unix(), 10))
		r.Header.Set("Webhook-Signature", messages.SignWebhook(key, coretest.WebhookDestination, signed.ID, signed.SignedAt, signed.Body))
		recorder := httptest.NewRecorder()
		webhook.ServeHTTP(recorder, r)
		if recorder.Code != http.StatusNoContent {
			t.Errorf("%s: got %d %s", name, recorder.Code, recorder.Body)
		}
	}
	for name, content := range map[string]string{"not PEM": "x", "not a key": "-----BEGIN PUBLIC KEY-----\nAAAA\n-----END PUBLIC KEY-----\n"} {
		testkit.AddSecrets(t, map[string][]byte{"webhook.pub": []byte(content)})
		if _, err := deposits.WebhookHandler(pg.Owner); err == nil || !strings.Contains(err.Error(), "webhook.pub") {
			t.Errorf("%s: got %v, want an error about webhook.pub", name, err)
		}
		if _, err := deposits.Loops(pg.Owner, nil); err == nil || !strings.Contains(err.Error(), "webhook.pub") {
			t.Errorf("%s, in the loops: got %v, want an error about webhook.pub", name, err)
		}
	}
}
