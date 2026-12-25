package coretest_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/santhosh-tekuri/jsonschema/v6"

	"flowbank/core/internal/coretest"
	"flowbank/core/internal/deposits/providerclient"
	"flowbank/pkg/messages"
	"flowbank/pkg/platform/secrets"
	"flowbank/pkg/platform/tlsconf"
)

// apiClient entra no provedor como os serviços: certificado de SECRETS_DIR, sem seguir redirecionamento.
func apiClient(t *testing.T, p *coretest.Provider, certificate string) *providerclient.ClientWithResponses {
	t.Helper()
	config, err := tlsconf.Client(certificate)
	must(t, err)
	transport := &http.Transport{TLSClientConfig: config}
	t.Cleanup(transport.CloseIdleConnections)
	c, err := providerclient.NewClientWithResponses(p.URL, providerclient.WithHTTPClient(&http.Client{
		Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}))
	must(t, err)
	return c
}

func create(t *testing.T, c *providerclient.ClientWithResponses, reference uuid.UUID, cents int64) *providerclient.CreateChargeResponse {
	t.Helper()
	r, err := c.CreateChargeWithResponse(t.Context(), providerclient.CreateChargeJSONRequestBody{Reference: reference, AmountCents: cents})
	must(t, err)
	return r
}

func wantProblem(t *testing.T, got *providerclient.Problem, contentType string, status int, code string) {
	t.Helper()
	if got == nil || got.Status != status || got.Code != code || got.Title == "" || contentType != "application/problem+json" {
		t.Errorf("got %+v as %q, want %d %s", got, contentType, status, code)
	}
}

func TestProviderCharges(t *testing.T) {
	p := coretest.FakeProvider(t)
	core, audit := apiClient(t, p, "core-worker-client"), apiClient(t, p, "audit-client")
	reference := uuid.New()
	first := create(t, core, reference, 1500).JSON200
	if first == nil || first.Id == "" || first.PaymentUrl == "" || first.Reference != reference || first.AmountCents != 1500 ||
		first.Status != providerclient.CreatedChargeStatusPending || first.SettledAt != nil {
		t.Fatalf("created %+v", first)
	}
	if again := create(t, core, reference, 1500).JSON200; again == nil || *again != *first {
		t.Errorf("the same reference gave %+v, want %+v", again, first)
	}

	for _, tc := range []struct {
		name      string
		client    *providerclient.ClientWithResponses
		reference uuid.UUID
		cents     int64
		status    int
		code      string
	}{
		{"same reference, other amount", core, reference, 1501, 409, "reference_conflict"},
		{"nothing", core, uuid.New(), 0, 400, "invalid_request"},
		{"above the limit", core, uuid.New(), 1_000_001, 400, "invalid_request"},
		{"no reference", core, uuid.Nil, 1, 400, "invalid_request"},
		{"created by the audit", audit, uuid.New(), 1, 403, "forbidden"},
	} {
		r := create(t, tc.client, tc.reference, tc.cents)
		if r.StatusCode() != tc.status {
			t.Errorf("%s: HTTP %d", tc.name, r.StatusCode())
		}
		wantProblem(t, r.ApplicationproblemJSON4XX, r.ContentType(), tc.status, tc.code)
		if _, exists := p.Charge(tc.reference); exists && tc.reference != reference {
			t.Errorf("%s: the charge exists", tc.name)
		}
	}
	malformed, err := core.CreateChargeWithBodyWithResponse(t.Context(), "application/json", strings.NewReader(`{"reference":`))
	must(t, err)
	wantProblem(t, malformed.ApplicationproblemJSON4XX, malformed.ContentType(), 400, "invalid_request")

	for _, c := range []*providerclient.ClientWithResponses{core, audit} {
		found, err := c.GetChargeByReferenceWithResponse(t.Context(), reference)
		must(t, err)
		if found.JSON200 == nil || found.JSON200.Id != first.Id || found.JSON200.Status != providerclient.ChargeStatusPending {
			t.Errorf("found %+v", found.JSON200)
		}
	}
	missing, err := audit.GetChargeByReferenceWithResponse(t.Context(), uuid.New())
	must(t, err)
	wantProblem(t, missing.ApplicationproblemJSON4XX, missing.ContentType(), 404, "not_found")

	for _, certificate := range []string{"", "core-worker"} { // nenhum, e um que é só de servidor
		if r, err := apiClient(t, p, certificate).GetChargeByReferenceWithResponse(t.Context(), reference); err == nil {
			t.Errorf("certificate %q got HTTP %d", certificate, r.StatusCode())
		}
	}
}

func TestProviderListsWhatWasPaid(t *testing.T) {
	p := coretest.FakeProvider(t)
	core, audit := apiClient(t, p, "core-worker-client"), apiClient(t, p, "audit-client")
	references := make([]uuid.UUID, 10)
	for i := range references {
		references[i] = uuid.New()
		create(t, core, references[i], int64(i+1))
	}
	p.Settle(t, references[0], providerclient.ChargeStatusPaid)
	time.Sleep(2 * time.Millisecond)
	from := time.Now()
	p.Settle(t, references[6], providerclient.ChargeStatusDeclined)
	p.Settle(t, references[7], providerclient.ChargeStatusExpired)
	for i, last := range map[int]providerclient.ChargeStatus{8: providerclient.ChargeStatusExpired, 9: providerclient.ChargeStatusDeclined} {
		p.Settle(t, references[i], providerclient.ChargeStatusPaid)
		p.Settle(t, references[i], last) // fora de ordem: a situação é a última, e só uma paga tem settled_at
	}
	var want []uuid.UUID
	for _, i := range []int{5, 3, 4, 1, 2} { // a ordem é a do pagamento, e não a da criação
		time.Sleep(time.Millisecond)
		p.Settle(t, references[i], providerclient.ChargeStatusPaid)
		want = append(want, references[i])
	}
	p.Settle(t, references[3], providerclient.ChargeStatusReturned) // continua na lista: foi paga

	var got []uuid.UUID
	pages := 0
	for cursor := (*string)(nil); ; pages++ {
		r, err := audit.ListChargesWithResponse(t.Context(), &providerclient.ListChargesParams{SettledFrom: from, Cursor: cursor})
		must(t, err)
		if r.JSON200 == nil {
			t.Fatalf("HTTP %d: %s", r.StatusCode(), r.Body)
		}
		for _, c := range r.JSON200.Items {
			got = append(got, c.Reference)
			if c.SettledAt == nil {
				t.Errorf("%s has no settled_at", c.Reference)
			}
		}
		if cursor = r.JSON200.NextCursor; cursor == nil {
			break
		}
	}
	if !slices.Equal(got, want) || pages < 1 {
		t.Errorf("in %d extra pages, got %v\nwant %v", pages, got, want)
	}
	bad, err := audit.ListChargesWithResponse(t.Context(), &providerclient.ListChargesParams{SettledFrom: from, Cursor: new("x")})
	must(t, err)
	wantProblem(t, bad.ApplicationproblemJSON4XX, bad.ContentType(), 400, "invalid_request")
	empty, err := audit.ListChargesWithResponse(t.Context(), &providerclient.ListChargesParams{SettledFrom: time.Now().Add(time.Hour)})
	must(t, err)
	if !strings.Contains(string(empty.Body), `"items":[]`) {
		t.Errorf("an empty list came as %s", empty.Body)
	}
}

type delivery struct {
	id, signature string
	at            time.Time
	body          []byte
	valid         bool
}

// receiver faz o papel do core-worker: confere a assinatura com a chave pública de SECRETS_DIR.
type receiver struct {
	addr string

	mu     sync.Mutex
	got    []delivery
	answer func(http.ResponseWriter, *http.Request)
}

func receive(t *testing.T) *receiver {
	t.Helper()
	file, err := secrets.Read("webhook.pub")
	must(t, err)
	block, _ := pem.Decode(file)
	if block == nil {
		t.Fatal("webhook.pub is not PEM")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	must(t, err)
	key, ok := parsed.(ed25519.PublicKey)
	if !ok {
		t.Fatalf("webhook.pub has a %T", parsed)
	}
	r := &receiver{}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		body, _ := io.ReadAll(q.Body)
		seconds, _ := strconv.ParseInt(q.Header.Get("webhook-timestamp"), 10, 64)
		d := delivery{id: q.Header.Get("webhook-id"), signature: q.Header.Get("webhook-signature"), at: time.Unix(seconds, 0), body: body}
		d.valid = q.Method == http.MethodPost && q.URL.Path == "/webhooks/provider" && q.Header.Get("content-type") == "application/json" &&
			messages.VerifyWebhook([]ed25519.PublicKey{key}, coretest.WebhookDestination, d.id, d.at, body, d.signature)
		r.mu.Lock()
		r.got = append(r.got, d)
		answer := r.answer
		r.mu.Unlock()
		if answer != nil {
			answer(w, q)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	server.TLS, err = tlsconf.Server("core-worker")
	must(t, err)
	server.TLS.NextProtos = []string{"http/1.1"}
	server.StartTLS()
	t.Cleanup(server.Close)
	r.addr = server.Listener.Addr().String()
	return r
}

func (r *receiver) deliveries() []delivery {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.got)
}

func (r *receiver) last(t *testing.T) delivery {
	t.Helper()
	all := r.deliveries()
	if len(all) == 0 {
		t.Fatal("nothing arrived")
	}
	return all[len(all)-1]
}

func send(t *testing.T, p *coretest.Provider, r *receiver, w coretest.Webhook) {
	t.Helper()
	if status, err := p.Send(t, r.addr, w); err != nil || status != http.StatusNoContent {
		t.Fatalf("HTTP %d, %v", status, err)
	}
}

func webhookSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	compiler := jsonschema.NewCompiler()
	compiler.AssertFormat()
	schema, err := compiler.Compile("../../../api/events.schema.json#/$defs/charge.v1")
	must(t, err)
	return schema
}

func TestProviderWebhooks(t *testing.T) {
	p := coretest.FakeProvider(t)
	r := receive(t)
	core := apiClient(t, p, "core-worker-client")
	reference := uuid.New()
	charge := create(t, core, reference, 1500).JSON200
	p.Settle(t, reference, providerclient.ChargeStatusExpired)
	expired := p.Webhook(t, reference)
	p.Settle(t, reference, providerclient.ChargeStatusPaid)
	paid := p.Webhook(t, reference)

	t.Run("signed", func(t *testing.T) {
		send(t, p, r, paid)
		d := r.last(t)
		if !d.valid || time.Since(d.at).Abs() > 5*time.Second || strings.Contains(d.id, ".") {
			t.Errorf("got %+v", d)
		}
		parsed, err := jsonschema.UnmarshalJSON(bytes.NewReader(d.body))
		must(t, err)
		if err := webhookSchema(t).Validate(parsed); err != nil {
			t.Error(err)
		}
		var content struct {
			Type string
			Data map[string]any
		}
		must(t, json.Unmarshal(d.body, &content))
		if content.Type != "charge.paid" || content.Data["charge_id"] != charge.Id || content.Data["reference"] != reference.String() ||
			content.Data["amount_cents"] != 1500.0 {
			t.Errorf("body %s", d.body)
		}
	})
	t.Run("repeated", func(t *testing.T) {
		before := r.last(t)
		time.Sleep(time.Until(before.at.Add(1100 * time.Millisecond)))
		send(t, p, r, paid)
		again := r.last(t)
		if again.id != before.id || !bytes.Equal(again.body, before.body) || !again.at.After(before.at) || again.signature == before.signature || !again.valid {
			t.Errorf("first %+v\nagain %+v", before, again)
		}
		if other := p.Webhook(t, reference); other.ID == paid.ID {
			t.Error("another webhook has the same id")
		}
	})
	t.Run("out of order", func(t *testing.T) {
		send(t, p, r, paid)
		send(t, p, r, expired)
		all := r.deliveries()
		if late := all[len(all)-1]; !late.valid || late.id != expired.ID || !strings.Contains(string(late.body), "charge.expired") {
			t.Errorf("last was %+v", late)
		}
	})
	t.Run("copied and old", func(t *testing.T) {
		old := paid
		old.SignedAt = time.Now().Add(-6 * time.Minute)
		old = p.Sign(old)
		send(t, p, r, old)
		first := r.last(t)
		send(t, p, r, old)
		if d := r.last(t); !d.valid || time.Since(d.at) < 5*time.Minute || d.signature != first.signature {
			t.Errorf("got %+v", d)
		}
	})
	t.Run("forged", func(t *testing.T) {
		signed := p.Sign(paid)
		changed := signed
		changed.Body = bytes.Replace(signed.Body, []byte("1500"), []byte("9500"), 1)
		_, stranger, err := ed25519.GenerateKey(rand.Reader)
		must(t, err)
		otherKey, otherDestination, otherID := signed, signed, signed
		otherKey.Signature = messages.SignWebhook(stranger, coretest.WebhookDestination, signed.ID, signed.SignedAt, signed.Body)
		otherDestination.Signature = messages.SignWebhook(p.WebhookKey, "outro", signed.ID, signed.SignedAt, signed.Body)
		otherID.ID = "msg_outro"
		for name, w := range map[string]coretest.Webhook{"body": changed, "key": otherKey, "destination": otherDestination, "id": otherID} {
			send(t, p, r, w)
			if d := r.last(t); d.valid || !bytes.Equal(d.body, w.Body) || d.id != w.ID {
				t.Errorf("%s: got %+v", name, d)
			}
		}
	})
	t.Run("unknown reference", func(t *testing.T) {
		send(t, p, r, coretest.Webhook{ID: "msg_1", Type: "charge.paid", At: time.Now(), ChargeID: "ch_1", Reference: uuid.New(), AmountCents: 1})
		if d := r.last(t); !d.valid || d.id != "msg_1" {
			t.Errorf("got %+v", d)
		}
	})
	t.Run("lies about the amount", func(t *testing.T) {
		p.Lie(t, reference, 999)
		send(t, p, r, p.Webhook(t, reference))
		if d := r.last(t); !d.valid || !strings.Contains(string(d.body), `"amount_cents":999}`) {
			t.Errorf("got %s", d.body)
		}
		found, err := core.GetChargeByReferenceWithResponse(t.Context(), reference)
		must(t, err)
		if found.JSON200 == nil || found.JSON200.AmountCents != 999 {
			t.Errorf("the query says %+v", found.JSON200)
		}
		if again := create(t, core, reference, 1500); again.JSON200 == nil { // a mentira não muda qual é o pedido
			t.Errorf("creating again gave HTTP %d", again.StatusCode())
		}
	})
	t.Run("the core answers", func(t *testing.T) {
		r.mu.Lock()
		r.answer = func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "https://"+r.addr+"/other")
			w.WriteHeader(http.StatusTemporaryRedirect)
		}
		r.mu.Unlock()
		before := len(r.deliveries())
		if status, err := p.Send(t, r.addr, paid); err != nil || status != http.StatusTemporaryRedirect || len(r.deliveries()) != before+1 {
			t.Errorf("HTTP %d, %v, %d deliveries", status, err, len(r.deliveries())-before)
		}
		if _, err := p.Send(t, "localhost:1", paid); err == nil {
			t.Error("nobody is there and Send found no error")
		}
	})
}

func TestProviderRedirectsAndGoesSilent(t *testing.T) {
	p := coretest.FakeProvider(t)
	core := apiClient(t, p, "core-worker-client")
	reference := uuid.New()

	p.Redirect("https://elsewhere.example/v1")
	r := create(t, core, reference, 10)
	if to := r.HTTPResponse.Header.Get("Location"); r.StatusCode() != http.StatusTemporaryRedirect || to != "https://elsewhere.example/v1/charges" {
		t.Errorf("HTTP %d to %q", r.StatusCode(), to)
	}
	if _, exists := p.Charge(reference); exists {
		t.Error("the redirect also created the charge")
	}

	p.Silence()
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if _, err := core.CreateChargeWithResponse(ctx, providerclient.CreateChargeJSONRequestBody{Reference: reference, AmountCents: 10}); ctx.Err() == nil {
		t.Errorf("answered while silent: %v", err)
	}
	created, exists := p.Charge(reference) // fez e não contou: por isso o core repete com a mesma referência
	if !exists {
		t.Fatal("the silent provider did not create the charge")
	}

	p.Answer()
	if again := create(t, core, reference, 10).JSON200; again == nil || again.Id != created.Id {
		t.Errorf("after the silence: %+v, want charge %s", again, created.Id)
	}
}

// Quem ainda espera um provedor calado não pode segurar o fim do teste.
func TestProviderEndsWithARequestPending(t *testing.T) {
	var conn net.Conn
	begin := time.Now()
	t.Run("provider", func(t *testing.T) {
		p := coretest.FakeProvider(t)
		p.Silence()
		config, err := tlsconf.Client("core-worker-client")
		must(t, err)
		config.ServerName = "localhost"
		conn, err = (&tls.Dialer{Config: config}).DialContext(t.Context(), "tcp", strings.TrimSuffix(strings.TrimPrefix(p.URL, "https://"), "/v1"))
		must(t, err)
		_, err = io.WriteString(conn, "GET /v1/charges HTTP/1.1\r\nHost: localhost\r\n\r\n")
		must(t, err)
		_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		if n, err := conn.Read(make([]byte, 1)); n != 0 || !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Errorf("read %d bytes, %v; want silence", n, err)
		}
	})
	_ = conn.Close()
	if took := time.Since(begin); took > 3*time.Second {
		t.Errorf("the end took %v", took)
	}
}
