import { Button, Dialog, EmptyState, LoadMore, ProblemAlert, Skeleton } from '@flowbank/shared/components'
import { formatDateTime } from '@flowbank/shared/format'
import { codeOf } from '@flowbank/shared/problem'
import { useAttempt } from '@flowbank/shared/useAttempt'
import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { useNavigate } from 'react-router'
import { api } from '../../api'
import { signedIn } from '../auth/session'
import type { components } from '../../schema'
import { currentUser } from '../auth/session'
import { useAct } from '../auth/useAct'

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

const decisions = {
  confirm: { label: 'Confirmar', title: 'Confirmar pedido', path: '/actions/{action_id}/confirm' },
  refuse: { label: 'Recusar', title: 'Recusar pedido', path: '/actions/{action_id}/deny' },
  withdraw: { label: 'Desistir', title: 'Desistir do pedido', path: '/actions/{action_id}/deny' },
} as const

type Decision = keyof typeof decisions

function consequence(action: Action, decision: Decision) {
  const unfreeze = action.kind === 'unfreeze_wallet'
  if (decision === 'confirm') return unfreeze ? 'A carteira volta a enviar dinheiro na hora.' : 'O pedido passa a valer na hora.'
  return `O pedido é encerrado sem ser aplicado.${unfreeze ? ' A carteira continua bloqueada.' : ''}`
}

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
  // currentUser confere um 401 passageiro antes de desistir: o SessionGate não ouve o /me.
  const me = useQuery({ queryKey: ['me'], staleTime: Infinity, queryFn: currentUser })
  // Na tela, e não na linha: depois de um 409 a linha some de "Aguardando" e o diálogo continua.
  const [asked, setAsked] = useState<{ action: Action; decision: Decision }>()
  const queryClient = useQueryClient()
  const refresh = () => queryClient.invalidateQueries({ queryKey: ['actions'] })
  const act = useAct({
    send: async () => {
      const { action, decision } = asked!
      try {
        return await api.POST(decisions[decision].path, { params: { path: { action_id: action.id } } })
      } catch (error) {
        if (codeOf(error) === 'already_decided') void refresh()
        throw error
      }
    },
    onSuccess: () => {
      setAsked(undefined)
      void refresh()
    },
  })
  const ask = (action: Action, decision: Decision) => {
    act.reset()
    setAsked({ action, decision })
  }
  return (
    <div className="mx-auto flex max-w-md flex-col gap-4">
      <title>Atos · Administração FlowBank</title>
      <h1 className="text-2xl font-bold">Atos</h1>
      <Button variant={all ? 'primary' : 'secondary'} className="self-start" aria-pressed={all} onClick={() => setAll(!all)}>
        Todos
      </Button>
      <ProblemAlert problem={list.error} />
      <ProblemAlert problem={me.error} />
      {!items && !list.error && <Skeleton />}
      {items?.length === 0 && <EmptyState title={all ? 'Nenhum pedido ainda.' : 'Nenhum pedido aguardando.'} />}
      {!!items?.length && (
        <ul className="divide-y divide-brand-soft">
          {items.map((action) => (
            <ActionRow key={action.id} action={action} me={me.data?.id} deciding={!!asked} onDecide={(decision) => ask(action, decision)} />
          ))}
        </ul>
      )}
      {/* Qualquer busca em curso: pedir a próxima página cancelaria o refazer da lista depois de uma decisão. */}
      <LoadMore hasMore={list.hasNextPage} loading={list.isFetching} onLoadMore={() => void list.fetchNextPage()} />
      <Dialog
        open={!!asked}
        title={asked ? decisions[asked.decision].title : ''}
        onClose={() => {
          if (!act.busy) setAsked(undefined)
        }}
        closeLabel="Voltar"
        closeDisabled={act.busy}
      >
        {asked && (
          <div className="flex flex-col gap-3">
            <p className="font-medium">{kinds[asked.action.kind]}</p>
            {asked.action.wallet_id && <p className="break-all font-mono text-sm">{asked.action.wallet_id}</p>}
            <p className="break-words">{asked.action.reason}</p>
            <p>{consequence(asked.action, asked.decision)}</p>
            <ProblemAlert problem={act.error} />
            <Button disabled={act.busy} onClick={act.run}>
              {decisions[asked.decision].label}
            </Button>
          </div>
        )}
      </Dialog>
      {/* Irmão do diálogo: aninhado, o close e o cancel dele subiriam até o de fora. */}
      {act.dialog}
    </div>
  )
}

function ActionRow({
  action,
  me,
  deciding,
  onDecide,
}: {
  action: Action
  me: string | undefined
  deciding: boolean
  onDecide: (decision: Decision) => void
}) {
  const navigate = useNavigate()
  // Sem useQuery: a consulta do cliente é auditada e só sai pelo clique.
  const owner = useAttempt({
    send: async () => (await api.GET('/customers', { params: { query: { q: action.wallet_id! } } })).data!.items,
  })
  const ownerId = owner.data?.[0]?.id
  // Por efeito: quem saiu da tela antes da resposta não é levado à ficha, e uma decisão aberta termina antes.
  useEffect(() => {
    if (ownerId && !deciding) void navigate(`/clientes/${ownerId}`, { state: { by: signedIn.id } })
  }, [ownerId, deciding, navigate])
  const own = me === action.requested_by
  const button = (decision: Decision) => (
    <Button variant={decision === 'confirm' ? 'primary' : 'secondary'} onClick={() => onDecide(decision)}>
      {decisions[decision].label}
    </Button>
  )
  return (
    <li className="flex flex-col gap-1 py-3">
      <p className="flex justify-between gap-3">
        <span className="font-medium">{kinds[action.kind]}</span>
        <span>{statusOf(action)}</span>
      </p>
      {action.wallet_id && <p className="break-all font-mono text-sm">{action.wallet_id}</p>}
      <p className="break-words">{action.reason}</p>
      <p className="text-sm text-muted">
        {formatDateTime(action.requested_at)}
        {me && (
          <>
            {' · '}
            <span>{own ? 'Você' : 'Outro administrador'}</span>
          </>
        )}
      </p>
      {me && action.status === 'pending' && own && <p className="text-sm">Outro administrador precisa confirmar.</p>}
      <div className="flex flex-wrap gap-2">
        {action.wallet_id && (
          <Button variant="secondary" disabled={owner.isPending} onClick={owner.mutate}>
            Ver cliente
          </Button>
        )}
        {me &&
          action.status === 'pending' &&
          (own ? (
            button('withdraw')
          ) : (
            <>
              {button('confirm')}
              {button('refuse')}
            </>
          ))}
      </div>
      <div aria-live="polite">{owner.data?.length === 0 && <p>Não encontramos o dono desta carteira.</p>}</div>
      <ProblemAlert problem={owner.error} />
    </li>
  )
}
