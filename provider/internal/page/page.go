// Package page atende a página de pagamento, a única parte do provider aberta ao navegador. A aparência é própria, para
// ficar claro que é outra empresa.
package page

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"flowbank/pkg/platform/fault"
	"flowbank/pkg/platform/telemetry"
	"flowbank/provider/internal/charges"
)

const maxBody = 4 << 10

var (
	//go:embed page.html
	source string
	//go:embed style.css
	style []byte

	pages = template.Must(template.New("page").Parse(source))
)

type view struct {
	Title, Message, Amount, Status, Warning string
	Accounts                                []charges.Account // com elas, há o formulário
}

var (
	invalid   = view{Title: "Pedido inválido", Message: "Não foi possível entender o pedido. Volte à página de pagamento e tente de novo."}
	forbidden = view{Title: "Pedido recusado", Message: "O pedido veio de outro site e não foi aceito."}
	notFound  = view{Title: "Página não encontrada", Message: "Esta página não foi encontrada. Confira o endereço de pagamento."}
	broken    = view{Title: "Algo deu errado", Message: "Tente de novo em instantes."}
)

var statuses = map[string]string{
	charges.Pending:  "Aguardando pagamento",
	charges.Paid:     "Pago",
	charges.Declined: "Recusado",
	charges.Expired:  "Vencida",
	charges.Returned: "Devolvida",
}

type server struct{ store charges.Store }

// New devolve as rotas da porta pública. Nada aqui registra o endereço pedido, que leva o token.
func New(store charges.Store) http.Handler {
	s := server{store}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { render(w, http.StatusNotFound, notFound) })
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		render(w, http.StatusOK, view{Title: "Provedor fictício", Message: "Este é o provedor de pagamentos fictício do FlowBank. Nenhum dinheiro é de verdade."})
	})
	mux.HandleFunc("GET /style.css", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		_, _ = w.Write(style)
	})
	mux.HandleFunc("GET /pay/{token}", s.show)
	mux.HandleFunc("POST /pay/{token}", s.submit)

	crossOrigin := http.NewCrossOriginProtection()
	crossOrigin.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { render(w, http.StatusForbidden, forbidden) }))
	protected := crossOrigin.Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		// origin: o Referer não leva o token, que está no caminho. Com no-referrer, o navegador mandaria "Origin: null" no
		// formulário, e a conferência de origem o recusaria.
		h.Set("Referrer-Policy", "origin")
		protected.ServeHTTP(w, r)
	})
}

func render(w http.ResponseWriter, status int, v view) {
	var out bytes.Buffer
	if err := pages.Execute(&out, v); err != nil {
		slog.Error("a página não pôde ser montada", "error", err)
		http.Error(w, broken.Message, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(out.Bytes())
}

func fail(ctx context.Context, w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, charges.ErrNotFound):
		render(w, http.StatusNotFound, notFound)
	case errors.Is(err, charges.ErrAccount):
		render(w, http.StatusBadRequest, invalid)
	default:
		slog.ErrorContext(ctx, "erro interno", "error", telemetry.SafeText(err))
		render(w, http.StatusInternalServerError, broken)
	}
}

func (s server) show(w http.ResponseWriter, r *http.Request) {
	c, err := s.store.ByToken(r.Context(), r.PathValue("token"))
	if err != nil {
		fail(r.Context(), w, err)
		return
	}
	s.charge(r.Context(), w, http.StatusOK, c, "")
}

func (s server) charge(ctx context.Context, w http.ResponseWriter, status int, c charges.Charge, warning string) {
	v := view{Title: "Cobrança", Amount: Money(c.AmountCents), Status: statuses[c.Status], Warning: warning}
	if c.Status == charges.Pending {
		var err error
		if v.Accounts, err = s.store.Accounts(ctx); err != nil {
			fail(ctx, w, err)
			return
		}
	}
	render(w, status, v)
}

func (s server) submit(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	if err := r.ParseForm(); err != nil {
		render(w, http.StatusBadRequest, invalid)
		return
	}
	ctx, token := r.Context(), r.PathValue("token")
	var c charges.Charge
	var err error
	switch action := r.PostForm.Get("action"); action {
	case "pay":
		c, err = s.store.Pay(ctx, token, r.PostForm.Get("account"))
		if errors.Is(err, charges.ErrFunds) {
			s.charge(ctx, w, http.StatusUnprocessableEntity, c, "Essa conta não tem saldo suficiente. Escolha outra.")
			return
		}
		if err == nil && c.Status == charges.Paid {
			err = fault.Point(ctx, "provider.paid", c.Reference.String())
		}
	case "decline":
		_, err = s.store.Decline(ctx, token)
	default:
		render(w, http.StatusBadRequest, invalid)
		return
	}
	if err != nil {
		fail(ctx, w, err)
		return
	}
	// Volta por GET: recarregar não envia o formulário de novo.
	http.Redirect(w, r, r.URL.EscapedPath(), http.StatusSeeOther) //nolint:gosec // o caminho deste servidor, já roteado para /pay/
}

// Money escreve centavos como "R$ 1.234,56", só com inteiros. cents não é negativo.
func Money(cents int64) string {
	units := strconv.FormatInt(cents/100, 10)
	for i := len(units) - 3; i > 0; i -= 3 {
		units = units[:i] + "." + units[i:]
	}
	return "R$ " + units + "," + strings.TrimPrefix(strconv.FormatInt(100+cents%100, 10), "1")
}
