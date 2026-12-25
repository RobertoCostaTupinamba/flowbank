// Command flowbank é o binário do serviço core.
package main

import (
	"context"
	"os"

	"flowbank/core"
)

func main() {
	os.Exit(core.Run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
