import { Button, EmptyState, focusRing, ProblemAlert } from '@flowbank/shared/components'
import { formatDateTime } from '@flowbank/shared/format'
import { formatCents } from '@flowbank/shared/money'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api } from '../../api'
import type { components } from '../../schema'
import { Pages } from '../transactions/pages'

type Notification = components['schemas']['Notification']

function message({ kind, amount_cents, counterparty_label }: Notification) {
  const value = amount_cents === null ? '' : ` de ${formatCents(amount_cents)}`
  return {
    transfer_received: `Você recebeu ${amount_cents === null ? 'uma transferência' : formatCents(amount_cents)}${counterparty_label ? ` de ${counterparty_label}` : ''}`,
    deposit_credited: `Depósito${value} creditado`,
    deposit_failed: `Depósito${value} não foi creditado`,
    reversal_requested: `Pedido de estorno${value} registrado`,
    reversal_approved: `Estorno${value} aprovado`,
    reversal_denied: `Estorno${value} recusado`,
    reversal_expired: `Pedido de estorno${value} vencido`,
    wallet_frozen: 'Uma carteira sua foi bloqueada',
    wallet_unfrozen: 'Uma carteira sua foi desbloqueada',
    limit_changed: 'Seu limite diário mudou',
    security_changed: 'Seus dados de acesso mudaram',
  }[kind]
}

export function NotificationsScreen() {
  const client = useQueryClient()
  const read = useMutation({
    mutationFn: (notification_id: string) =>
      api.POST('/notifications/{notification_id}/read', { params: { path: { notification_id } } }),
    onSuccess: () => client.invalidateQueries({ queryKey: ['notifications'] }),
  })
  return (
    <>
      <title>Avisos · FlowBank</title>
      <h1 className="mb-4 text-2xl font-bold">Avisos</h1>
      <ProblemAlert problem={read.error} />
      <Pages
        queryKey={['notifications', 'list']}
        page={async (cursor, signal) => (await api.GET('/notifications', { params: { query: { cursor } }, signal })).data!}
        empty={<EmptyState title="Nenhum aviso" />}
        row={(notification) => (
          <li key={notification.id} className="flex flex-col items-start gap-1 py-3">
            <p className={`break-words ${notification.read_at ? '' : 'font-bold'}`}>{message(notification)}</p>
            <p className="text-sm text-muted">
              {formatDateTime(notification.created_at)}
              {!notification.read_at && ' · Não lido'}
            </p>
            <div className="flex flex-wrap items-center gap-3">
              {notification.transaction_id && (
                <Link
                  to={`/transacoes/${notification.transaction_id}`}
                  className={`inline-flex min-h-11 items-center rounded-sm font-medium text-brand underline ${focusRing}`}
                >
                  Ver transação
                </Link>
              )}
              {!notification.read_at && (
                <Button variant="secondary" disabled={read.isPending} onClick={() => read.mutate(notification.id)}>
                  Marcar como lido
                </Button>
              )}
            </div>
          </li>
        )}
      />
    </>
  )
}
