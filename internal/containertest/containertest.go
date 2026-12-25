// Package containertest cria os containers dos testes. Só testes o usam.
package containertest

import (
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
)

const attempts = 5

// Run é testcontainers.Run, com a remoção no fim do teste.
//
// Os pacotes de um mesmo go test dividem o reaper, o container que apaga os que sobram. Quem o encontra criado e
// ainda não iniciado recebe um erro que a biblioteca não repete; Run repete, e só esse. Nele os arquivos de opts
// ainda não foram lidos.
func Run(t *testing.T, image string, opts ...testcontainers.ContainerCustomizer) (*testcontainers.DockerContainer, error) {
	t.Helper()
	for attempt := 1; ; attempt++ {
		c, err := testcontainers.Run(t.Context(), image, opts...)
		testcontainers.CleanupContainer(t, c) // também o de uma tentativa que falhou
		if attempt == attempts || !reaperNotStarted(err) {
			return c, err
		}
		time.Sleep(time.Second)
	}
}

func reaperNotStarted(err error) bool { // a biblioteca não dá um tipo a este erro
	return err != nil && strings.Contains(err.Error(), "wait for reaper") &&
		strings.Contains(err.Error(), `unexpected container status "created"`)
}
