import { http, HttpResponse } from 'msw'
import type { components } from '../../schema'

type S = components['schemas']

const entry = {
  transaction_id: '019b5170-0a00-7000-8000-000000000001',
  type: 'transfer',
  amount_cents: -1500,
  balance_after_cents: 123456,
  counterparty_label: 'Bruno Fictício',
  description: 'Almoço',
  created_at: '2026-12-20T12:00:00Z',
} satisfies S['StatementEntry']

export const handlers = [
  http.get('*/v1/wallets/:walletId/statement', () => HttpResponse.json({ items: [entry], next_cursor: null })),
]
