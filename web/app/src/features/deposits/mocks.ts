import { http, HttpResponse } from 'msw'
import type { components } from '../../schema'

type S = components['schemas']

const deposit = {
  id: '019b5170-0a00-7000-8000-000000000001',
  wallet_id: '019b5170-0a00-7000-8000-000000000001',
  amount_cents: 5000,
  status: 'awaiting_payment',
  payment_url: 'http://pagamento.localhost:18090/charges/ficticia',
  transaction_id: null,
  created_at: '2026-12-20T12:00:00Z',
} satisfies S['Deposit']

export const handlers = [
  http.get('*/v1/deposits', () => HttpResponse.json({ items: [deposit], next_cursor: null })),
  http.post('*/v1/deposits', () => HttpResponse.json(deposit, { status: 202 })),
  http.get('*/v1/deposits/:depositId', () => HttpResponse.json(deposit)),
]
