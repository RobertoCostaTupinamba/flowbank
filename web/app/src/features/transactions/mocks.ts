import { http, HttpResponse } from 'msw'
import type { components } from '../../schema'

export const transaction = {
  id: '019b5170-0a00-7000-8000-000000000001',
  type: 'transfer',
  status: 'completed',
  rejection_code: null,
  amount_cents: 1500,
  source: { kind: 'own_wallet', wallet_id: '019b5170-0a00-7000-8000-000000000001', label: 'Principal' },
  destination: { kind: 'other_user', wallet_id: null, label: 'Bruno Fictício' },
  description: 'Almoço',
  reverses_transaction_id: null,
  reversed_by_transaction_id: null,
  reversal_requestable: true,
  created_at: '2026-12-20T12:00:00Z',
} satisfies components['schemas']['Transaction']

export const handlers = [
  http.get('*/v1/transactions', () => HttpResponse.json({ items: [transaction], next_cursor: null })),
  http.get('*/v1/transactions/:transactionId', () => HttpResponse.json(transaction)),
]
