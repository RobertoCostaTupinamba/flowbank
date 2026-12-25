package provider

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"

	"github.com/google/uuid"

	"flowbank/pkg/platform/sqlite"
	"flowbank/pkg/platform/telemetry"
	"flowbank/provider/internal/charges"
	"flowbank/provider/internal/page"
	"flowbank/provider/schema"
)

func dataFile() string { return cmp.Or(os.Getenv("DATA_FILE"), "/data/provider.db") }

// operator devolve o comando do operador que args pede, ou nil se não for um. Nenhum repete o que recebeu nem mostra o
// endereço de pagamento: um endereço colado no lugar da referência leva o token.
func operator(args []string, out io.Writer) func(context.Context, charges.Store) error {
	if len(args) != 4 && len(args) != 5 {
		return nil
	}
	switch name := args[1] + " " + args[2]; {
	case name == "account fund" && len(args) == 5:
		account := args[3]
		cents, err := strconv.ParseInt(args[4], 10, 64)
		if err != nil || cents < 1 {
			return nil
		}
		return func(ctx context.Context, store charges.Store) error {
			total, err := store.Fund(ctx, account, cents)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(out, "saldo: %s\n", page.Money(total))
			return err
		}
	case (name == "charge show" || name == "charge return") && len(args) == 4:
		reference, err := uuid.Parse(args[3])
		if err != nil {
			return nil
		}
		return func(ctx context.Context, store charges.Store) error {
			act := store.ByReference
			if args[2] == "return" {
				act = store.Return
			}
			c, err := act(ctx, reference)
			if err != nil {
				return err
			}
			paidAt, payer := "-", cmp.Or(c.Payer, "-")
			if !c.SettledAt.IsZero() {
				paidAt = c.SettledAt.Format("2006-01-02T15:04:05Z07:00")
			}
			_, err = fmt.Fprintf(out, "referência: %s\nvalor: %s\nsituação: %s\npaga em: %s\nconta: %s\n",
				c.Reference, page.Money(c.AmountCents), c.Status, paidAt, payer)
			return err
		}
	}
	return nil
}

// operate roda command no arquivo do serviço, que pode estar no ar.
func operate(ctx context.Context, command func(context.Context, charges.Store) error, errOut io.Writer) int {
	err := func() error {
		// Sem isto, um DATA_FILE errado criaria um arquivo novo, e a resposta seria sobre ele.
		if _, err := os.Stat(dataFile()); err != nil {
			return errors.New("DATA_FILE: o arquivo do provider não foi encontrado")
		}
		data, err := sqlite.Open(ctx, dataFile(), schema.SQL)
		if err != nil {
			return fmt.Errorf("DATA_FILE: %w", err)
		}
		defer func() { _ = data.Close() }()
		return command(ctx, charges.Store{DB: data})
	}()
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "flowbank provider: %s\n", telemetry.SafeText(err))
		return 1
	}
	return 0
}
