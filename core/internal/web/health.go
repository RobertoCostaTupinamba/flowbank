package web

import (
	"context"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const readyTimeout = time.Second

// Healthz responde 200 sem corpo: o processo está de pé.
func Healthz(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }

// Readyz responde 200 sem corpo se o banco responder em 1 s, e 503 se não. Usa uma conexão própria: com o conjunto
// todo ocupado, o banco continua respondendo.
func Readyz(pool *pgxpool.Pool) http.HandlerFunc {
	var own *pgxpool.Pool
	if pool != nil {
		config := pool.Config()
		config.MaxConns, config.MinConns, config.MinIdleConns = 1, 0, 0
		config.ConnConfig.Tracer = nil // uma consulta a cada poucos segundos só esconderia as outras
		own, _ = pgxpool.NewWithConfig(context.Background(), config)
	}
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), readyTimeout)
		defer cancel()
		if own == nil || own.Ping(ctx) != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}
}
