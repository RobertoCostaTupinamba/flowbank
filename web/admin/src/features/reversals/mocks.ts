import { http, HttpResponse } from 'msw'
import type { components } from '../../schema'

type S = components['schemas']

const reversal = {
  id: '019b5170-0a00-7000-8000-000000000001',
  transaction_id: '019b5170-0a00-7000-8000-000000000001',
  amount_cents: 150000,
  sender_user_id: '019b5170-0a00-7000-8000-000000000001',
  recipient_user_id: '019b5170-0a00-7000-8000-000000000002',
  recipient_balance_cents: 200000,
  reason: 'Enviei para a pessoa errada.',
  status: 'pending',
  required_approvals: 2,
  approved_by: [],
  created_at: '2026-12-20T12:00:00Z',
  expires_at: '2026-12-27T12:00:00Z',
} satisfies S['AdminReversal']

export const handlers = [
  http.get('*/v1/reversal-requests', () => HttpResponse.json({ items: [reversal], next_cursor: null })),
  http.post('*/v1/reversal-requests/:requestId/approve', () =>
    HttpResponse.json({ ...reversal, approved_by: ['019b5170-0a00-7000-8000-000000000001'] }),
  ),
  http.post('*/v1/reversal-requests/:requestId/deny', () => HttpResponse.json({ ...reversal, status: 'denied' })),
]
