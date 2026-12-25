package deposits

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"flowbank/core/internal/deposits/providerclient"
	"flowbank/pkg/platform/process"
	"flowbank/pkg/platform/tlsconf"
)

const (
	callTimeout = 5 * time.Second
	maxAnswer   = 64 << 10
)

var errUnknownCharge = errors.New("o provedor não conhece a cobrança")

// provider é a API do provedor, sempre no endereço da configuração.
type provider struct {
	api  *providerclient.Client
	page string // como começa todo endereço de pagamento, com a barra
}

// direct não passa por http.Client, que seguiria redirecionamentos.
type direct struct{ http.RoundTripper }

func (d direct) Do(r *http.Request) (*http.Response, error) { return d.RoundTrip(r) }

func newProvider() (p provider, err error) {
	page, err := process.ProviderPage()
	if err != nil {
		return p, err
	}
	p.page = page + "/pay/"
	address := cmp.Or(os.Getenv("PROVIDER_URL"), "https://provider:8443/v1")
	if u, err := url.Parse(address); err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Path != "/v1" {
		return p, fmt.Errorf("PROVIDER_URL=%s: use https, nome, porta e caminho, como https://provider:8443/v1", process.Quote(address))
	}
	config, err := tlsconf.Client("core-worker-client")
	if err != nil {
		return p, err
	}
	p.api, err = providerclient.NewClient(address, providerclient.WithHTTPClient(direct{otelhttp.NewTransport(&http.Transport{TLSClientConfig: config})}))
	return p, err
}

// create cria a cobrança do depósito, ou recebe a mesma se ela já existe. Só devolve uma que confere com o pedido.
func (p provider) create(ctx context.Context, deposit uuid.UUID, cents int64) (charge providerclient.CreatedCharge, err error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	response, err := p.api.CreateCharge(ctx, providerclient.CreateChargeJSONRequestBody{Reference: deposit, AmountCents: cents})
	if err != nil {
		return charge, err
	}
	defer func() { _ = response.Body.Close() }()
	if err := read(response, &charge); err != nil {
		return charge, err
	}
	if charge.Id == "" || charge.Reference != deposit || charge.AmountCents != cents {
		return charge, errors.New("a cobrança criada não é a do pedido")
	}
	if !strings.HasPrefix(charge.PaymentUrl, p.page) {
		return charge, errors.New("o endereço de pagamento não começa como PROVIDER_PAGE_URL")
	}
	return charge, nil
}

// find consulta a cobrança do depósito. Se o provedor não a conhece, o erro é errUnknownCharge.
func (p provider) find(ctx context.Context, deposit uuid.UUID) (charge providerclient.Charge, err error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	response, err := p.api.GetChargeByReference(ctx, deposit)
	if err != nil {
		return charge, err
	}
	defer func() { _ = response.Body.Close() }()
	if err := read(response, &charge); err != nil {
		return charge, err
	}
	if charge.Reference != deposit || charge.AmountCents < 1 {
		return charge, errors.New("a cobrança consultada não é a do pedido")
	}
	return charge, nil
}

// read lê a resposta para into. O erro não repete nada dela, que pode ter o endereço de pagamento.
func read(response *http.Response, into any) error {
	body := json.NewDecoder(io.LimitReader(response.Body, maxAnswer))
	if response.StatusCode == http.StatusOK {
		if body.Decode(into) != nil {
			return errors.New("a resposta do provedor é ilegível")
		}
		return nil
	}
	// Só vale o 404 do contrato. O de um caminho errado do provedor é igual a ele: newProvider é que o impede.
	var problem providerclient.Problem
	if response.StatusCode == http.StatusNotFound && body.Decode(&problem) == nil && problem.Code == "not_found" {
		return errUnknownCharge
	}
	return fmt.Errorf("o provedor respondeu HTTP %d", response.StatusCode)
}
