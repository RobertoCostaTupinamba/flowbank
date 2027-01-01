import { http, HttpResponse } from 'msw'
import type { components } from '../../schema'

type S = components['schemas']

export const entry = {
  transaction_id: '019b5170-0a00-7000-8000-000000000001',
  type: 'transfer',
  amount_cents: -1500,
  balance_after_cents: 123456,
  counterparty_label: 'Bruno Fictício',
  description: 'Almoço',
  created_at: '2026-12-20T12:00:00Z',
} satisfies S['StatementEntry']

export const handlers = [
  http.get('*/v1/wallets/:walletId/statement', ({ request }) => {
    const query = new URL(request.url).searchParams
    // O lançamento é às 9h de São Paulo: o dia em UTC é o mesmo.
    const day = entry.created_at.slice(0, 10)
    const inPeriod = (query.get('from') ?? day) <= day && day <= (query.get('to') ?? day)
    return HttpResponse.json({ items: inPeriod ? [entry] : [], next_cursor: null })
  }),
]
