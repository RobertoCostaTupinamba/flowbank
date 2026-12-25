import { Card, focusRing, ProblemAlert, Skeleton } from '@flowbank/shared/components'
import { formatDateTime } from '@flowbank/shared/format'
import { formatCents } from '@flowbank/shared/money'
import { useQuery } from '@tanstack/react-query'
import { Link, useParams } from 'react-router'
import { api } from '../../api'
import { rejectionText } from '../../pending/labels'
import { live } from '../../queries'
import { typeText } from './describe'

const link = `rounded-sm font-medium text-brand underline ${focusRing}`

export function TransactionScreen() {
  const { transactionId = '' } = useParams()
  const { data: transaction, error } = useQuery({
    ...live,
    queryKey: ['transactions', transactionId],
    queryFn: async ({ signal }) =>
      (await api.GET('/transactions/{transaction_id}', { params: { path: { transaction_id: transactionId } }, signal })).data!,
  })
  return (
    <>
      <title>Transação · FlowBank</title>
      <h1 className="mb-4 text-2xl font-bold">Transação</h1>
      <ProblemAlert problem={error} />
      {!transaction && !error && <Skeleton />}
      {transaction && (
        <div className="flex flex-col items-start gap-3">
          <Card className="w-full">
            <p className="text-3xl font-bold">{formatCents(transaction.amount_cents)}</p>
            <dl className="mt-3 grid grid-cols-[auto_1fr] gap-x-4 gap-y-2">
              {[
                ['Tipo', typeText[transaction.type]],
                ['Situação', transaction.status === 'rejected' ? 'Recusada' : 'Concluída'],
                ['Motivo', transaction.rejection_code && rejectionText[transaction.rejection_code]],
                ['De', transaction.source.label],
                ['Para', transaction.destination.label],
                ['Descrição', transaction.description],
                ['Data', formatDateTime(transaction.created_at)],
                ['Comprovante', transaction.id],
              ].map(
                ([term, value]) =>
                  value && (
                    <div key={term} className="contents">
                      <dt className="text-muted">{term}</dt>
                      <dd className="min-w-0 break-words">{value}</dd>
                    </div>
                  ),
              )}
            </dl>
          </Card>
          {transaction.reverses_transaction_id && (
            <Link to={`/transacoes/${transaction.reverses_transaction_id}`} className={link}>
              Ver a transferência original
            </Link>
          )}
          {transaction.reversed_by_transaction_id && (
            <Link to={`/transacoes/${transaction.reversed_by_transaction_id}`} className={link}>
              Estornada: ver o estorno
            </Link>
          )}
        </div>
      )}
    </>
  )
}
