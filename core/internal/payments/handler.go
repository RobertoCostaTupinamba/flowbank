// Package payments atende carteiras e transferências.
package payments

import "github.com/jackc/pgx/v5/pgxpool"

// AppHandler tem as operações do cliente.
type AppHandler struct{ pool *pgxpool.Pool }

// NewAppHandler é chamado uma vez, ao iniciar o processo. Um erro impede o início.
func NewAppHandler(pool *pgxpool.Pool) (AppHandler, error) { return AppHandler{pool}, nil }
