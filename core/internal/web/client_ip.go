package web

import (
	"context"
	"net/http"
	"net/netip"
)

type clientIPKey struct{}

// withClientIP guarda no ctx o endereço da conexão. Não lê X-Forwarded-For nem parecidos: qualquer um os escreve, e quem
// os forjasse escaparia do limite de tentativas.
func withClientIP(r *http.Request) *http.Request {
	remote, _ := netip.ParseAddrPort(r.RemoteAddr) // o net/http sempre o preenche assim
	ip := remote.Addr().Unmap().WithZone("").String()
	return r.WithContext(context.WithValue(r.Context(), clientIPKey{}, ip))
}

// ClientIP é o IP de quem fez o pedido, sem a porta e sempre na mesma forma, para servir de chave: IPv4 dentro de IPv6
// vira IPv4, e a zona sai. Só existe no ctx de um tratador atendido por Handler; fora dele, é vazio.
func ClientIP(ctx context.Context) string {
	ip, _ := ctx.Value(clientIPKey{}).(string)
	return ip
}
