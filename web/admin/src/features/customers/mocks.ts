import { http, HttpResponse } from 'msw'
import type { components } from '../../schema'

type S = components['schemas']

const customer = {
  id: '019b5170-0a00-7000-8000-000000000001',
  email: 'ana@exemplo.test',
  display_name: 'Ana Fictícia',
  created_at: '2026-12-20T12:00:00Z',
} satisfies S['Customer']

const detail = {
  customer,
  second_factor_enabled: true,
  daily_limit_cents: 500000,
  daily_used_cents: 1500,
  wallets: [{ id: '019b5170-0a00-7000-8000-000000000001', name: 'Principal', balance_cents: 123456, frozen_at: null }],
} satisfies S['CustomerDetail']

const transaction = {
  id: '019b5170-0a00-7000-8000-000000000001',
  type: 'transfer',
  status: 'completed',
  rejection_code: null,
  amount_cents: 1500,
  source_wallet_id: '019b5170-0a00-7000-8000-000000000001',
  destination_wallet_id: '019b5170-0a00-7000-8000-000000000002',
  created_at: '2026-12-20T12:00:00Z',
} satisfies S['AdminTransaction']

export const handlers = [
  http.get('*/v1/customers', () => HttpResponse.json({ items: [customer] })),
  http.get('*/v1/customers/:userId', () => HttpResponse.json(detail)),
  http.get('*/v1/customers/:userId/transactions', () => HttpResponse.json({ items: [transaction], next_cursor: null })),
]
