// Command flowbank é o binário do serviço audit.
package main

import (
	"context"
	"os"

	"flowbank/audit"
)

func main() {
	os.Exit(audit.Run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
