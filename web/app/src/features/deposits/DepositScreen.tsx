import { Card, focusRing, ProblemAlert, Skeleton } from '@flowbank/shared/components'
import { formatDateTime } from '@flowbank/shared/format'
import { formatCents } from '@flowbank/shared/money'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect } from 'react'
import { Link, useParams } from 'react-router'
import { api } from '../../api'
import { live } from '../../queries'
import { statusText } from './status'

const link = `inline-flex min-h-11 items-center rounded-sm font-medium text-brand underline ${focusRing}`

export function DepositScreen() {
  const { depositId = '' } = useParams()
  const client = useQueryClient()
  const { data: deposit, error } = useQuery({
    ...live,
    queryKey: ['deposits', depositId],
    queryFn: async ({ signal }) =>
      (await api.GET('/deposits/{deposit_id}', { params: { path: { deposit_id: depositId } }, signal })).data!,
    // Creditado e encerrado não mudam mais. Recusado e vencido ainda podem virar creditado.
    refetchInterval: ({ state }) => {
      const current = state.data
      if (current?.status === 'credited' || current?.status === 'closed') return false
      return current?.status === 'requested' && !current.payment_url ? 2_000 : 5_000
    },
  })
  const credited = deposit?.status === 'credited'
  useEffect(() => {
    // Saldo, extrato e histórico passaram a incluir o crédito.
    if (credited) void client.invalidateQueries({ predicate: (query) => query.queryKey[0] !== 'deposits' })
  }, [client, credited])
  // O endereço vem do servidor: só http e https viram link.
  const payment =
    deposit?.status === 'awaiting_payment' && /^https?:\/\//.test(deposit.payment_url ?? '') ? deposit.payment_url! : null

  return (
    <>
      <title>Depósito · FlowBank</title>
      <h1 className="mb-4 text-2xl font-bold">Depósito</h1>
      <ProblemAlert problem={error} />
      {!deposit && !error && <Skeleton />}
      {deposit && (
        <div className="flex flex-col items-start gap-3">
          <Card className="w-full">
            <p className="text-3xl font-bold">{formatCents(deposit.amount_cents)}</p>
            <p role="status" className="font-medium">
              {statusText[deposit.status]}
            </p>
            <p className="text-sm text-muted">Pedido em {formatDateTime(deposit.created_at)}</p>
          </Card>
          {payment && (
            <a
              href={payment}
              target="_blank"
              rel="noopener noreferrer"
              className={`inline-flex min-h-12 items-center justify-center rounded-full bg-brand px-6 py-2 text-center font-bold text-white hover:bg-brand-dark ${focusRing}`}
            >
              Pagar na página do provedor (abre em outra aba)
            </a>
          )}
          {deposit.transaction_id && (
            <Link
              to={`/transacoes/${deposit.transaction_id}`}
              className={link}
            >
              Ver transação
            </Link>
          )}
        </div>
      )}
    </>
  )
}
