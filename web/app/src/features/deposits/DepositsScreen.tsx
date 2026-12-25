import { Amount, EmptyState, ListRow, QuickAction } from '@flowbank/shared/components'
import { formatDateTime } from '@flowbank/shared/format'
import { api } from '../../api'
import { Pages } from '../transactions/pages'
import { statusText } from './status'

export function DepositsScreen() {
  return (
    <>
      <title>Depósitos · FlowBank</title>
      <h1 className="mb-4 text-2xl font-bold">Depósitos</h1>
      <div className="mb-4 flex">
        <QuickAction to="/depositos/novo" icon="deposit" label="Novo depósito" />
      </div>
      <Pages
        queryKey={['deposits', 'list']}
        page={async (cursor, signal) => (await api.GET('/deposits', { params: { query: { cursor } }, signal })).data!}
        empty={<EmptyState title="Nenhum depósito ainda" />}
        row={(deposit) => (
          <ListRow
            key={deposit.id}
            to={`/depositos/${deposit.id}`}
            title={statusText[deposit.status]}
            detail={formatDateTime(deposit.created_at)}
            end={<Amount cents={deposit.amount_cents} />}
          />
        )}
      />
    </>
  )
}
