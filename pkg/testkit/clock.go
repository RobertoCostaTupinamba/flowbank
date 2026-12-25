package testkit

import (
	"sync"
	"time"

	"flowbank/pkg/platform/totp"
)

// Clock é a hora que o teste entrega ao código por parâmetro: a real, mais o que o teste adiantar. O valor zero já
// serve. O relógio do banco não muda; para ele, há PostgresNearMidnight e coretest.At.
type Clock struct {
	mu    sync.Mutex
	ahead time.Duration
}

// Now devolve a hora do teste.
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().Add(c.ahead)
}

// Advance adianta o relógio.
func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ahead += d
}

// NextCode adianta o relógio em 30 segundos e devolve o código do novo intervalo. Cada código vale uma vez, e assim
// o teste não espera o próximo. Quem confere tem de usar este relógio; para um processo de verdade, que usa a hora
// real, escolha o intervalo com totp.Code: o anterior, o atual e o seguinte são aceitos, nessa ordem.
func (c *Clock) NextCode(secret []byte) string {
	c.mu.Lock() // adiantar e ler sem soltar: duas chamadas ao mesmo tempo dariam o mesmo código
	defer c.mu.Unlock()
	c.ahead += 30 * time.Second
	return totp.Code(secret, time.Now().Add(c.ahead).Unix()/30)
}
