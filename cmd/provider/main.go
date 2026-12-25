// Command flowbank é o binário do serviço provider.
package main

import (
	"context"
	"os"

	"flowbank/provider"
)

func main() {
	os.Exit(provider.Run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
