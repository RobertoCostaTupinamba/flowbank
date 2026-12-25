import { http, HttpResponse } from 'msw'
import type { components } from '../../schema'

type S = components['schemas']

const deposit = {
  id: '019b5170-0a00-7000-8000-000000000001',
  user_id: '019b5170-0a00-7000-8000-000000000001',
  wallet_id: '019b5170-0a00-7000-8000-000000000001',
  amount_cents: 5000,
  provider_amount_cents: 4000,
  status: 'under_review',
  created_at: '2026-12-20T12:00:00Z',
} satisfies S['AdminDeposit']

export const handlers = [http.get('*/v1/deposits', () => HttpResponse.json({ items: [deposit], next_cursor: null }))]
