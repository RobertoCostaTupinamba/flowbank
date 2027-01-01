import { Amount, Card, EmptyState, focusRing, ProblemAlert, QuickAction, Skeleton } from '@flowbank/shared/components'
import { formatCents } from '@flowbank/shared/money'
import { queryOptions, useQuery } from '@tanstack/react-query'
import { useId } from 'react'
import { Link } from 'react-router'
import { api } from '../../api'
import { live, meQuery, walletsQuery } from '../../queries'
import { TodayLimit } from '../limits/TodayLimit'
import { RecentRow } from './RecentRow'

const dashboardQuery = queryOptions({
  ...live,
  queryKey: ['dashboard'],
  queryFn: async ({ signal }) => (await api.GET('/dashboard', { signal })).data!,
})

// O painel só traz totais por dia: com quem foi cada movimento vem do histórico.
const recentQuery = queryOptions({
  ...live,
  queryKey: ['transactions', 'recent'],
  queryFn: async ({ signal }) => (await api.GET('/transactions', { params: { query: { limit: 5 } }, signal })).data!.items,
})

export function DashboardScreen() {
  const me = useQuery(meQuery)
  const wallets = useQuery(walletsQuery)
  const dashboard = useQuery(dashboardQuery)
  const recent = useQuery(recentQuery)
  const movementsId = useId()
  const first = wallets.data?.[0]

  return (
    <div className="flex flex-col gap-8">
      <title>Visão geral · FlowBank</title>
      <div>
        <h1 className="sr-only">Visão geral</h1>
        {me.data && (
          <p className="text-muted">
            Olá, <b className="text-xl text-ink">{me.data.display_name}</b>
          </p>
        )}
      </div>
      <ProblemAlert problem={wallets.error ?? dashboard.error} />
      {wallets.data && !first ? (
        <EmptyState title="Você ainda não tem carteira" action={{ to: '/carteiras', label: 'Criar carteira' }}>
          Crie uma para depositar, receber e transferir.
        </EmptyState>
      ) : (
        <>
          <section>
            <h2 className="font-bold">Saldo total</h2>
            {dashboard.data ? (
              <p>
                <Amount cents={dashboard.data.total_balance_cents} className="text-4xl" />
              </p>
            ) : (
              !dashboard.error && <Skeleton lines={1} />
            )}
            <p className="text-sm text-muted">Dinheiro fictício</p>
          </section>
          {first && (
            <nav aria-label="Atalhos" className="grid grid-cols-4 gap-2">
              <QuickAction to="/transferir" icon="transfer" label="Transferir" />
              <QuickAction to="/depositos/novo" icon="deposit" label="Depositar" />
              <QuickAction to={`/carteiras/${first.id}/extrato`} icon="statement" label="Extrato" />
              <QuickAction to="/carteiras" icon="wallets" label="Carteiras" />
            </nav>
          )}
          <section>
            <h2 id={movementsId} className="font-bold">
              Últimos movimentos
            </h2>
            <ProblemAlert problem={recent.error} />
            {recent.data === undefined ? (
              !recent.error && <Skeleton />
            ) : recent.data.length === 0 ? (
              <p className="mt-2 text-muted">Nenhum movimento ainda.</p>
            ) : (
              <ul aria-labelledby={movementsId} className="divide-y divide-brand-soft">
                {recent.data.map((transaction) => (
                  <RecentRow key={transaction.id} transaction={transaction} />
                ))}
              </ul>
            )}
            {dashboard.data && (
              <p className="mt-2 text-sm text-muted">
                Em 30 dias entraram {formatCents(dashboard.data.in_cents)} e saíram {formatCents(dashboard.data.out_cents)}.
              </p>
            )}
            <Link
              to="/transacoes"
              className={`mt-2 inline-flex min-h-11 items-center rounded-sm font-semibold text-brand underline ${focusRing}`}
            >
              Ver histórico
            </Link>
          </section>
          {me.data && (
            <Card>
              <TodayLimit me={me.data} now={me.dataUpdatedAt} />
            </Card>
          )}
        </>
      )}
    </div>
  )
}
