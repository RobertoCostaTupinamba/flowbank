// Package secrets lê os segredos montados como arquivo.
package secrets

import (
	"fmt"
	"os"
)

// Read devolve o conteúdo exato do segredo, lido de $SECRETS_DIR ou, sem ela, de /run/secrets.
// O erro diz o nome do segredo, nunca o conteúdo.
func Read(name string) ([]byte, error) {
	dir := os.Getenv("SECRETS_DIR")
	if dir == "" {
		dir = "/run/secrets"
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("segredo %q: %w", name, err)
	}
	defer func() { _ = root.Close() }()
	content, err := root.ReadFile(name)
	if err != nil {
		return nil, fmt.Errorf("segredo %q: %w", name, err)
	}
	if len(content) == 0 {
		return nil, fmt.Errorf("segredo %q: arquivo vazio", name)
	}
	return content, nil
}
