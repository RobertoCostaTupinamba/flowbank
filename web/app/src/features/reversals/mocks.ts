import { http, HttpResponse } from 'msw'
import type { components } from '../../schema'

type S = components['schemas']

const reversal = {
  id: '019b5170-0a00-7000-8000-000000000002',
  transaction_id: '019b5170-0a00-7000-8000-000000000001',
  amount_cents: 1500,
  role: 'sender',
  reason: 'Enviei para a pessoa errada.',
  status: 'pending',
  denial_reason: null,
  created_at: '2026-12-20T12:00:00Z',
  expires_at: '2026-12-27T12:00:00Z',
} satisfies S['ReversalRequest']

export const handlers = [
  http.post('*/v1/transactions/:transactionId/reversal-requests', () => HttpResponse.json(reversal, { status: 201 })),
  http.get('*/v1/reversal-requests', () => HttpResponse.json({ items: [reversal], next_cursor: null })),
]
