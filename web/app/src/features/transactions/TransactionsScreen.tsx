import { Amount, EmptyState, ListRow } from '@flowbank/shared/components'
import { formatDateTime } from '@flowbank/shared/format'
import { api } from '../../api'
import { describe, typeText } from './describe'
import { Pages } from './pages'

export function TransactionsScreen() {
  return (
    <>
      <title>Histórico · FlowBank</title>
      <h1 className="mb-4 text-2xl font-bold">Histórico</h1>
      <Pages
        queryKey={['transactions', 'list']}
        page={async (cursor, signal) => (await api.GET('/transactions', { params: { query: { cursor } }, signal })).data!}
        empty={<EmptyState title="Nenhuma movimentação ainda" />}
        row={(transaction) => {
          const { title, direction } = describe(transaction)
          return (
            <ListRow
              key={transaction.id}
              to={`/transacoes/${transaction.id}`}
              title={title}
              detail={[
                typeText[transaction.type],
                formatDateTime(transaction.created_at),
                transaction.status === 'rejected' && 'Recusada',
              ]
                .filter(Boolean)
                .join(' · ')}
              end={<Amount cents={transaction.amount_cents} direction={direction} />}
            />
          )
        }}
      />
    </>
  )
}
