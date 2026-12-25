//go:build !faultinject

// Package fault tem os pontos de parada dos testes de queda. Só a compilação com -tags faultinject os liga.
package fault

import "context"

// Point não faz nada nesta compilação.
func Point(ctx context.Context, name, subject string) error { return nil }
