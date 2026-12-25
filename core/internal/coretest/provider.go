package coretest

import (
	"bytes"
	"cmp"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"flowbank/core/internal/deposits/providerclient"
	"flowbank/internal/pki"
	"flowbank/pkg/messages"
	"flowbank/pkg/platform/tlsconf"
	"flowbank/pkg/testkit"
)

const (
	// WebhookDestination é o identificador do FlowBank no provedor, que entra na assinatura dos webhooks.
	WebhookDestination = "flowbank-local"

	maxCharge = 1_000_000
	pageSize  = 2 // pequena: quem ignora next_cursor perde cobranças já no teste
)

// Provider faz o papel do provedor diante do core-worker. A API é a de provider.openapi.yaml, com TLS mútuo, e os
// webhooks são assinados com a chave cuja pública está em webhook.pub. Nada acontece sozinho: é o teste que paga
// (Settle), envia (Webhook e Send), mente (Lie), redireciona (Redirect) ou se cala (Silence, ou não chamar Send).
type Provider struct {
	URL        string // "https://localhost:porta/v1"; com testkit.Proxy na frente, o certificado continua valendo
	WebhookKey ed25519.PrivateKey

	client *http.Client

	mu       sync.Mutex
	charges  []*charge
	silent   bool
	redirect string
}

type charge struct {
	providerclient.CreatedCharge
	requested int64 // o que o core pediu; AmountCents pode ser mentira
	changedAt time.Time
}

// FakeProvider sobe o provedor falso até o fim do teste e junta a SECRETS_DIR o que o core-worker e o audit leem para
// falar com ele: ca.crt, os certificados core-worker, core-worker-client e audit-client, e webhook.pub.
func FakeProvider(t *testing.T) *Provider {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	testkit.AddSecrets(t, providerSecrets(t, public))
	p := &Provider{WebhookKey: private}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/charges", p.create)
	mux.HandleFunc("GET /v1/charges", p.list)
	mux.HandleFunc("GET /v1/charges/by-reference/{reference}", p.find)
	ended := make(chan struct{})
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		silent, redirect := p.silent, p.redirect
		p.mu.Unlock()
		switch {
		case redirect != "":
			http.Redirect(w, r, redirect+strings.TrimPrefix(r.URL.RequestURI(), "/v1"), http.StatusTemporaryRedirect) //nolint:gosec // destino escolhido pelo teste
		case silent:
			mux.ServeHTTP(httptest.NewRecorder(), r)
			select {
			case <-r.Context().Done():
			case <-ended:
			}
			panic(http.ErrAbortHandler) // cai a conexão, sem resposta
		default:
			mux.ServeHTTP(w, r)
		}
	}))
	if server.TLS, err = tlsconf.Server("provider", "core-worker-client", "audit-client"); err != nil {
		t.Fatal(err)
	}
	server.StartTLS()
	_, port, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	p.URL = "https://localhost:" + port + "/v1"

	config, err := tlsconf.Client("")
	if err != nil {
		t.Fatal(err)
	}
	config.ServerName = "core-worker" // o nome de produção, embora o do teste atenda em outro endereço
	transport := &http.Transport{TLSClientConfig: config}
	p.client = &http.Client{Transport: transport, Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	t.Cleanup(func() {
		transport.CloseIdleConnections()
		close(ended)
		server.Close()
	})
	return p
}

func providerSecrets(t *testing.T, webhookKey ed25519.PublicKey) map[string][]byte {
	t.Helper()
	ca, err := pki.NewCA()
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(webhookKey)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"ca.crt": ca.CertPEM, "webhook.pub": pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})}
	for _, c := range []struct {
		file, name string
		issue      func(name string) (cert, key []byte, err error)
	}{
		{"provider", "localhost", ca.Server}, // é por onde os testes entram
		{"core-worker", "core-worker", ca.Server},
		{"core-worker-client", "core-worker-client", ca.Client},
		{"audit-client", "audit-client", ca.Client},
	} {
		if files[c.file+".crt"], files[c.file+".key"], err = c.issue(c.name); err != nil {
			t.Fatal(err)
		}
	}
	return files
}

// Redirect responde a tudo com 307 para o mesmo caminho em to, um endereço como URL, sem fazer o que foi pedido, até Answer.
func (p *Provider) Redirect(to string) { p.behave(false, to) }

// Silence faz o que for pedido, mas não responde: quem pediu espera até desistir. Vale até Answer.
func (p *Provider) Silence() { p.behave(true, "") }

// Answer volta ao normal. Quem já estava esperando continua sem resposta.
func (p *Provider) Answer() { p.behave(false, "") }

func (p *Provider) behave(silent bool, redirect string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.silent, p.redirect = silent, redirect
}

func (p *Provider) byReference(reference uuid.UUID) *charge {
	for _, c := range p.charges {
		if c.Reference == reference {
			return c
		}
	}
	return nil
}

func (c *charge) public() providerclient.Charge {
	return providerclient.Charge{Id: c.Id, Reference: c.Reference, AmountCents: c.AmountCents, SettledAt: c.SettledAt,
		Status: providerclient.ChargeStatus(c.Status)}
}

// Charge devolve a cobrança, se o core já a criou.
func (p *Provider) Charge(reference uuid.UUID) (found providerclient.Charge, exists bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if c := p.byReference(reference); c != nil {
		return c.public(), true
	}
	return found, false
}

func (p *Provider) change(t *testing.T, reference uuid.UUID, change func(*charge)) {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	c := p.byReference(reference)
	if c == nil {
		t.Fatalf("o provedor falso não tem a cobrança %s", reference)
	}
	change(c)
}

// Settle muda a situação da cobrança. Aceita qualquer ordem, como pagar uma vencida: o provedor simulado não faz isso,
// mas um de verdade pode fazer. Só uma cobrança paga, ou paga e devolvida, tem settled_at. Não envia nada.
func (p *Provider) Settle(t *testing.T, reference uuid.UUID, status providerclient.ChargeStatus) {
	t.Helper()
	p.change(t, reference, func(c *charge) {
		now := time.Now().UTC()
		c.Status, c.changedAt = providerclient.CreatedChargeStatus(status), now
		switch status {
		case providerclient.ChargeStatusPaid:
			c.SettledAt = &now
		case providerclient.ChargeStatusReturned: // foi paga, e a data continua
		default:
			c.SettledAt = nil
		}
	})
}

// Lie troca o valor que o provedor informa, nas consultas e nos próximos Webhook.
func (p *Provider) Lie(t *testing.T, reference uuid.UUID, cents int64) {
	t.Helper()
	p.change(t, reference, func(c *charge) { c.AmountCents = cents })
}

// Webhook é um aviso do provedor. Send completa o que estiver vazio nos três últimos campos.
type Webhook struct {
	ID          string // o webhook-id: repetir é enviar o mesmo Webhook de novo
	Type        string // "charge.paid", "charge.declined" ou "charge.expired"
	At          time.Time
	ChargeID    string
	Reference   uuid.UUID
	AmountCents int64

	SignedAt  time.Time // vazio: a hora de cada envio, como o provedor faz ao repetir
	Body      []byte    // vazio: o JSON dos campos acima
	Signature string    // vazio: a de WebhookKey, sobre ID, SignedAt e Body
}

// Webhook monta o aviso da situação atual da cobrança, sem enviá-lo. Cada chamada dá outro ID. Para trocar a ordem,
// monte um depois de cada Settle e envie na ordem que quiser.
func (p *Provider) Webhook(t *testing.T, reference uuid.UUID) (w Webhook) {
	t.Helper()
	p.change(t, reference, func(c *charge) {
		if c.Status == providerclient.CreatedChargeStatusPending || c.Status == providerclient.CreatedChargeStatusReturned {
			t.Fatalf("o provedor não avisa de cobrança %s", c.Status)
		}
		w = Webhook{ID: "msg_" + rand.Text(), Type: "charge." + string(c.Status), At: c.changedAt, ChargeID: c.Id,
			Reference: reference, AmountCents: c.AmountCents}
	})
	return w
}

// Sign preenche SignedAt, Body e Signature, se vazios. Enviar o resultado duas vezes é repetir a mesma cópia; mudar um
// campo dele antes de enviar é adulterar a mensagem.
func (p *Provider) Sign(w Webhook) Webhook {
	if w.SignedAt.IsZero() {
		w.SignedAt = time.Now()
	}
	if w.Body == nil {
		type data struct {
			ChargeID    string    `json:"charge_id"`
			Reference   uuid.UUID `json:"reference"`
			AmountCents int64     `json:"amount_cents"`
		}
		w.Body, _ = json.Marshal(struct { // com estes tipos, só falharia com um ano fora de 0 a 9999
			Type      string    `json:"type"`
			Timestamp time.Time `json:"timestamp"`
			Data      data      `json:"data"`
		}{w.Type, w.At.UTC().Truncate(time.Second), data{w.ChargeID, w.Reference, w.AmountCents}})
	}
	if w.Signature == "" {
		w.Signature = messages.SignWebhook(p.WebhookKey, WebhookDestination, w.ID, w.SignedAt, w.Body)
	}
	return w
}

// Send entrega o aviso ao core-worker que atende em addr, "host:porta", e devolve a resposta dele. Envia uma vez só:
// as novas tentativas do provedor são outras chamadas. Pode ser chamado de várias goroutines.
func (p *Provider) Send(t *testing.T, addr string, w Webhook) (status int, err error) {
	t.Helper()
	w = p.Sign(w)
	r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://"+addr+"/webhooks/provider", bytes.NewReader(w.Body))
	if err != nil {
		return 0, err
	}
	r.Host = "core-worker:8443"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Webhook-Id", w.ID)
	r.Header.Set("Webhook-Timestamp", strconv.FormatInt(w.SignedAt.Unix(), 10))
	r.Header.Set("Webhook-Signature", w.Signature)
	response, err := p.client.Do(r)
	if err != nil {
		return 0, err
	}
	defer func() { _ = response.Body.Close() }()
	_, _ = io.Copy(io.Discard, response.Body)
	return response.StatusCode, nil
}

func (p *Provider) create(w http.ResponseWriter, r *http.Request) {
	if r.TLS.PeerCertificates[0].Subject.CommonName != "core-worker-client" {
		problem(w, http.StatusForbidden, "forbidden")
		return
	}
	var asked providerclient.CreateChargeJSONRequestBody
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&asked)
	if err != nil || asked.Reference == uuid.Nil || asked.AmountCents < 1 || asked.AmountCents > maxCharge {
		problem(w, http.StatusBadRequest, "invalid_request")
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	c := p.byReference(asked.Reference)
	if c == nil {
		id := "ch_" + rand.Text()
		c = &charge{requested: asked.AmountCents, CreatedCharge: providerclient.CreatedCharge{Id: id, Reference: asked.Reference,
			AmountCents: asked.AmountCents, Status: providerclient.CreatedChargeStatusPending,
			PaymentUrl: "http://provider.localhost:18090/pay/" + rand.Text()}}
		p.charges = append(p.charges, c)
	}
	if c.requested != asked.AmountCents {
		problem(w, http.StatusConflict, "reference_conflict")
		return
	}
	respond(w, "application/json", http.StatusOK, c.CreatedCharge)
}

func (p *Provider) find(w http.ResponseWriter, r *http.Request) {
	reference, err := uuid.Parse(r.PathValue("reference"))
	if err != nil {
		problem(w, http.StatusBadRequest, "invalid_request")
		return
	}
	c, exists := p.Charge(reference)
	if !exists {
		problem(w, http.StatusNotFound, "not_found")
		return
	}
	respond(w, "application/json", http.StatusOK, c)
}

func (p *Provider) list(w http.ResponseWriter, r *http.Request) {
	from, err := time.Parse(time.RFC3339, r.URL.Query().Get("settled_from"))
	skip, cursorErr := strconv.ParseUint(cmp.Or(r.URL.Query().Get("cursor"), "0"), 10, 31)
	if err != nil || cursorErr != nil {
		problem(w, http.StatusBadRequest, "invalid_request")
		return
	}
	paid := []providerclient.Charge{} // vazia, e não null
	p.mu.Lock()
	for _, c := range p.charges {
		if c.SettledAt != nil && !c.SettledAt.Before(from) {
			paid = append(paid, c.public())
		}
	}
	p.mu.Unlock()
	slices.SortStableFunc(paid, func(a, b providerclient.Charge) int { return a.SettledAt.Compare(*b.SettledAt) })
	begin := min(int(skip), len(paid)) //nolint:gosec // lido com 31 bits
	end := min(begin+pageSize, len(paid))
	var next *string
	if end < len(paid) {
		next = new(strconv.Itoa(end))
	}
	respond(w, "application/json", http.StatusOK, map[string]any{"items": paid[begin:end], "next_cursor": next})
}

func problem(w http.ResponseWriter, status int, code string) {
	respond(w, "application/problem+json", status, providerclient.Problem{Title: http.StatusText(status), Status: status, Code: code})
}

func respond(w http.ResponseWriter, contentType string, status int, body any) {
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body) // se a conexão caiu, quem pediu já sabe
}
