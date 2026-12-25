import { Amount, EmptyState, ListRow } from '@flowbank/shared/components'
import { formatDateTime } from '@flowbank/shared/format'
import { formatCents } from '@flowbank/shared/money'
import { useQuery } from '@tanstack/react-query'
import { useParams } from 'react-router'
import { api } from '../../api'
import { walletsQuery } from '../../queries'
import { typeText } from '../transactions/describe'
import { Pages } from '../transactions/pages'

export function StatementScreen() {
  const { walletId = '' } = useParams()
  const wallet = useQuery(walletsQuery).data?.find((w) => w.id === walletId)
  return (
    <>
      <title>Extrato · FlowBank</title>
      <h1 className="text-2xl font-bold">Extrato</h1>
      <p className="mb-4 text-muted">{wallet?.name}</p>
      <Pages
        queryKey={['statement', walletId]}
        page={async (cursor, signal) =>
          (
            await api.GET('/wallets/{wallet_id}/statement', {
              params: { path: { wallet_id: walletId }, query: { cursor } },
              signal,
            })
          ).data!
        }
        empty={<EmptyState title="Nenhum lançamento nesta carteira" />}
        row={(entry) => (
          <ListRow
            key={entry.transaction_id}
            to={`/transacoes/${entry.transaction_id}`}
            title={entry.counterparty_label}
            detail={`${typeText[entry.type]} · ${formatDateTime(entry.created_at)}`}
            end={
              <>
                <Amount cents={entry.amount_cents} direction={entry.amount_cents < 0 ? 'out' : 'in'} />
                <span className="block text-sm text-muted">Saldo {formatCents(entry.balance_after_cents)}</span>
              </>
            }
          />
        )}
      />
    </>
  )
}
