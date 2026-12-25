import { Amount, ListRow } from '@flowbank/shared/components'
import { formatDateTime } from '@flowbank/shared/format'
import type { components } from '../../schema'

type Transaction = components['schemas']['Transaction']

// Com quem foi e para que lado o dinheiro andou, do ponto de vista de quem consulta.
function describe({ type, source, destination }: Transaction): { title: string; direction?: 'in' | 'out' } {
  if (type === 'deposit') return { title: `Depósito · ${source.label}`, direction: 'in' }
  if (source.kind === 'own_wallet' && destination.kind === 'own_wallet') return { title: `De ${source.label} para ${destination.label}` }
  const name = type === 'reversal' ? 'Estorno' : 'Transferência'
  return source.kind === 'own_wallet'
    ? { title: `${name} para ${destination.label}`, direction: 'out' }
    : { title: `${name} de ${source.label}`, direction: 'in' }
}

export function RecentRow({ transaction }: { transaction: Transaction }) {
  const { title, direction } = describe(transaction)
  // Recusada não moveu dinheiro: sem sinal, para não parecer que saiu.
  const note = transaction.status === 'rejected' ? 'Recusada' : direction ? undefined : 'Entre suas carteiras'
  return (
    <ListRow
      to={`/transacoes/${transaction.id}`}
      title={title}
      detail={formatDateTime(transaction.created_at)}
      end={
        <span className="flex flex-col">
          <Amount
            cents={transaction.amount_cents}
            direction={note ? undefined : direction}
            className={note === 'Recusada' ? 'text-muted' : ''}
          />
          {note && <span className="text-sm text-muted">{note}</span>}
        </span>
      }
    />
  )
}
