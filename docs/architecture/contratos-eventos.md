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

A cada 1 segundo, ou imediatamente se o ciclo anterior achou algo, o worker faz duas transações curtas.

1. **Reserva.** Escolhe um evento e conta a tentativa **antes** de entregar:

   ```sql
   UPDATE outbox_events SET
     status = CASE WHEN attempts >= 8 THEN 'dead' ELSE 'pending' END,
     last_error = CASE WHEN attempts >= 8 THEN coalesce(last_error, 'processo interrompido durante a entrega') ELSE last_error END,
     attempts = least(attempts + 1, 8),
     next_attempt_at = now() + $1::interval * power(2, attempts) * (0.5 + random() / 2)
    WHERE id = (SELECT id FROM outbox_events
                 WHERE status = 'pending' AND next_attempt_at <= now()
                 ORDER BY next_attempt_at, id LIMIT 1
                 FOR UPDATE SKIP LOCKED)
   RETURNING *;
   ```

   `$1` é `OUTBOX_RETRY_BASE`. Se o evento voltou como `dead`, não há o que entregar.
2. **Entrega.** Trava o evento com `SELECT ... WHERE id = $1 AND status = 'pending' FOR UPDATE`, chama o consumidor passando a mesma transação, marca `delivered` e faz COMMIT.
3. **Falhou**, inclusive por `panic`: `ROLLBACK`. Depois, em um `UPDATE` à parte, grava `last_error` e, na oitava tentativa, `dead`.

**Por que contar antes.** Se a entrega derrubar o processo, por falta de memória por exemplo, o `ROLLBACK` apagaria também a contagem, e o mesmo evento derrubaria o worker para sempre, na frente de todos os outros. Contado antes, ele espera a sua vez, os demais passam, e após oito quedas a reserva seguinte o marca como morto.

Vários workers podem rodar juntos: `SKIP LOCKED` impede que dois reservem o mesmo evento, e a trava da entrega impede que dois o entreguem.

| Tentativa que falhou | 1 | 2 | 3 | 4 | 5 | 6 | 7 | 8 |
|---|---|---|---|---|---|---|---|---|
| Próxima em até | 1 s | 2 s | 4 s | 8 s | 16 s | 32 s | 64 s | morto |

O prazo conta da reserva e é sorteado entre metade e o total do valor. Quando a oitava tentativa derruba o processo, ninguém grava `dead` na hora: isso ocorre na reserva seguinte, em até 128 s. Se o banco cair entre a reserva e a entrega, a tentativa conta mesmo sem ter havido defeito no evento; é o preço aceito, e `replay` a zera.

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

// Handler aplica o efeito usando tx. Devolver erro desfaz tx; a nova tentativa já está agendada.
type Handler func(ctx context.Context, tx pgx.Tx, e Event) error
```
