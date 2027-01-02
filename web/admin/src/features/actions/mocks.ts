import { http, HttpResponse } from 'msw'
import type { components } from '../../schema'

type S = components['schemas']

const action = {
  id: '019b5170-0a00-7000-8000-000000000001',
  kind: 'unfreeze_wallet',
  user_id: null,
  wallet_id: '019b5170-0a00-7000-8000-000000000001',
  deposit_id: null,
  new_limit_cents: null,
  reason: 'Identidade conferida.',
  status: 'pending',
  requested_by: '019b5170-0a00-7000-8000-000000000002',
  requested_at: '2026-12-20T12:00:00Z',
  decided_by: null,
  decided_at: null,
} satisfies S['AdminAction']

const decided = (status: S['AdminAction']['status']) => ({
  ...action,
  status,
  decided_by: '019b5170-0a00-7000-8000-000000000001',
  decided_at: '2026-12-20T12:00:00Z',
})

export const handlers = [
  http.get('*/v1/actions', ({ request }) => {
    const status = new URL(request.url).searchParams.get('status')
    return HttpResponse.json({ items: [action].filter((a) => !status || a.status === status), next_cursor: null })
  }),
  // O bloqueio vale na hora; o desbloqueio espera outra pessoa. O teste do contrato chama sem corpo.
  http.post('*/v1/actions', async ({ request }) => {
    const input = (await request.json().catch(() => null)) as S['ActionInput'] | null
    const applied = { ...action, kind: 'freeze_wallet', status: 'applied', decided_at: action.requested_at } satisfies S['AdminAction']
    return HttpResponse.json(input?.kind === 'freeze_wallet' ? applied : action, { status: 201 })
  }),
  http.post('*/v1/actions/:actionId/confirm', () => HttpResponse.json(decided('applied'))),
  http.post('*/v1/actions/:actionId/deny', () => HttpResponse.json(decided('denied'))),
]
