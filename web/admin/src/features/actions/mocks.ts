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
  http.get('*/v1/actions', () => HttpResponse.json({ items: [action], next_cursor: null })),
  http.post('*/v1/actions', () => HttpResponse.json(action, { status: 201 })),
  http.post('*/v1/actions/:actionId/confirm', () => HttpResponse.json(decided('applied'))),
  http.post('*/v1/actions/:actionId/deny', () => HttpResponse.json(decided('denied'))),
]
