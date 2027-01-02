import { Button, EmptyState, LoadMore, ProblemAlert, Skeleton } from '@flowbank/shared/components'
import { formatDateTime } from '@flowbank/shared/format'
import { useInfiniteQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { api } from '../../api'
import type { components } from '../../schema'

type S = components['schemas']
type Action = S['AdminAction']

const kinds: Record<S['ActionKind'], string> = {
  freeze_wallet: 'Bloqueio de carteira',
  unfreeze_wallet: 'Desbloqueio de carteira',
  lower_limit: 'Redução de limite',
  raise_limit: 'Aumento de limite',
  revoke_sessions: 'Encerramento de sessões',
  close_deposit: 'Encerramento de depósito',
  reset_second_factor: 'Redefinição do segundo fator',
}

const statuses: Record<Action['status'], string> = {
  pending: 'Aguardando',
  applied: 'Aplicado',
  denied: 'Recusado',
  cancelled: 'Cancelado',
  expired: 'Vencido',
}

const statusOf = (action: Action) =>
  action.status === 'denied' && action.decided_by === action.requested_by ? 'Desistência' : statuses[action.status]

export function ActionsScreen() {
  const [all, setAll] = useState(false)
  const status = all ? undefined : 'pending'
  const list = useInfiniteQuery({
    queryKey: ['actions', status ?? 'all'],
    initialPageParam: undefined as string | undefined,
    queryFn: async ({ pageParam: cursor, signal }) => (await api.GET('/actions', { params: { query: { status, cursor } }, signal })).data!,
    getNextPageParam: (last) => last.next_cursor ?? undefined,
    // A fila não é auditada: refaz ao voltar à aba, e nunca por tempo, que manteria a sessão viva.
    refetchOnWindowFocus: 'always',
  })
  const items = list.data?.pages.flatMap((page) => page.items)
  return (
    <div className="mx-auto flex max-w-md flex-col gap-4">
      <title>Atos · Administração FlowBank</title>
      <h1 className="text-2xl font-bold">Atos</h1>
      <Button variant={all ? 'primary' : 'secondary'} className="self-start" aria-pressed={all} onClick={() => setAll(!all)}>
        Todos
      </Button>
      <ProblemAlert problem={list.error} />
      {!items && !list.error && <Skeleton />}
      {items?.length === 0 && <EmptyState title={all ? 'Nenhum pedido ainda.' : 'Nenhum pedido aguardando.'} />}
      {!!items?.length && (
        <ul className="divide-y divide-brand-soft">
          {items.map((action) => (
            <li key={action.id} className="flex flex-col gap-1 py-3">
              <p className="flex justify-between gap-3">
                <span className="font-medium">{kinds[action.kind]}</span>
                <span>{statusOf(action)}</span>
              </p>
              {action.wallet_id && <p className="break-all font-mono text-sm">{action.wallet_id}</p>}
              <p className="break-words">{action.reason}</p>
              <p className="text-sm text-muted">{formatDateTime(action.requested_at)}</p>
            </li>
          ))}
        </ul>
      )}
      <LoadMore hasMore={list.hasNextPage} loading={list.isFetchingNextPage} onLoadMore={() => void list.fetchNextPage()} />
    </div>
  )
}
