// Command flowbank é o binário do serviço risk.
package main

import (
	"context"
	"os"

	"flowbank/risk"
)

func main() {
	os.Exit(risk.Run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
