# Contratos dos eventos

Um evento é um fato já gravado. Ele nasce na mesma transação do banco que moveu o dinheiro, então não existe transferência sem evento nem evento de transferência desfeita.

| Evento | Quando | Quem consome | Efeito |
|---|---|---|---|
| [transfer.completed.v1](contracts/events/transfer.completed.v1.schema.json) | Transferência concluída | `notifications` | Avisa quem recebeu |
| [reversal.completed.v1](contracts/events/reversal.completed.v1.schema.json) | Estorno concluído | `notifications` | Avisa quem havia enviado |

Depósitos e rejeições não geram evento, porque ninguém os consumiria. Os esquemas trazem um exemplo completo.

## Garantias

- **Entrega ao menos uma vez.** O consumidor precisa tolerar repetição e usa o `id` do evento para isso: `UNIQUE (event_id, user_id)` com `ON CONFLICT DO NOTHING`.
- **Efeito único no FlowBank.** O aviso e a marca de entregue são gravados na mesma transação.
- **Sem ordem garantida.** Um evento com falha não segura os seguintes. A tela ordena pela data.
- **Versão no nome.** Campo novo opcional mantém a versão. Mudar ou remover campo cria `.v2`.
- **Destinatário.** O consumidor avisa `destination_user_id`, exceto se for igual a `initiated_by`. A regra serve aos dois eventos, porque no estorno o destino é quem havia enviado.

## Entrega

1. A cada 1 segundo, ou imediatamente se o ciclo anterior achou algo, o worker executa:

   ```sql
   SELECT * FROM outbox_events
    WHERE status = 'pending' AND next_attempt_at <= now()
    ORDER BY next_attempt_at, id LIMIT 1
    FOR UPDATE SKIP LOCKED;
   ```

2. Abre um `SAVEPOINT` e chama o consumidor, passando a mesma transação.
3. Deu certo: marca `delivered` e faz COMMIT.
4. Falhou, inclusive por `panic`: volta ao `SAVEPOINT`, soma 1 em `attempts`, grava `last_error` e agenda a próxima.

Vários workers podem rodar juntos: `SKIP LOCKED` impede que dois peguem o mesmo evento.

| Falha nº | 1 | 2 | 3 | 4 | 5 | 6 | 7 | 8 |
|---|---|---|---|---|---|---|---|---|
| Próxima em até | 1 s | 2 s | 4 s | 8 s | 16 s | 32 s | 64 s | morto |

A espera real é sorteada entre metade e o total do valor. Se o banco cair no meio, nada é gravado e a tentativa não conta.

**Eventos mortos** ficam na mesma tabela com `status = 'dead'` e disparam alerta. Depois de corrigir a causa, `flowbank outbox replay <id>` ou `--all-dead` os devolve a `pending` com zero tentativas.

## Interface interna

```go
package outbox

type Event struct {
	ID            uuid.UUID
	Type          string
	TransactionID uuid.UUID
	OccurredAt    time.Time
	Traceparent   *string
	Data          json.RawMessage
}

// Append grava o evento na transação de quem chama.
func Append(ctx context.Context, tx pgx.Tx, eventType string, transactionID uuid.UUID, data any) error

// Handler aplica o efeito usando tx. Devolver erro agenda nova tentativa.
type Handler func(ctx context.Context, tx pgx.Tx, e Event) error
```
