package ledger_test

import (
	"testing"

	"flowbank/core/internal/ledger"
	"flowbank/core/internal/ledger/ledgertest"
)

// Cada caso pula, com mensagem, enquanto receber ErrNotImplemented. O ledger está pronto quando nenhum pula.
func TestLedger(t *testing.T) {
	ledgertest.Contract(t, ledgertest.Ledger{
		Lock:          ledger.Lock,
		Transfer:      ledger.Transfer,
		CreditDeposit: ledger.CreditDeposit,
		Reverse:       ledger.Reverse,
	})
}
