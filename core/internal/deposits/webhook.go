package deposits

import (
	"io"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"flowbank/core/internal/web"
	"flowbank/pkg/platform/process"
)

const maxWebhook = 16 << 10

// WebhookHandler recebe os avisos do provedor. Ainda não confere a assinatura nem guarda nada: responde 501, que faz o
// provedor tentar de novo. É chamado uma vez, ao iniciar o processo. Um erro impede o início.
func WebhookHandler(_ *pgxpool.Pool) (http.Handler, error) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", web.NotFound)
	mux.HandleFunc("POST /webhooks/provider", func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhook)); err != nil {
			web.WriteError(w, r, web.Problem{Status: http.StatusBadRequest, Code: "invalid_request", Title: "Não foi possível entender o aviso."})
			return
		}
		web.WriteError(w, r, web.ErrNotImplemented)
	})
	// O provedor está fora do sistema: o trace_id é sempre nosso.
	return otelhttp.NewHandler(process.TimeLimit(otelhttp.RouteMiddleware(mux)), "http", otelhttp.WithRouteTracking(),
		otelhttp.WithPublicEndpointFn(func(*http.Request) bool { return true })), nil
}
