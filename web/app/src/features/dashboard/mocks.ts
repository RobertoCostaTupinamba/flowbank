import { http, HttpResponse } from 'msw'
import type { components } from '../../schema'

type S = components['schemas']

// Os 30 dias terminam hoje.
function dashboard(): S['Dashboard'] {
  const days = Array.from({ length: 30 }, (_, i) => ({
    date: new Date(Date.now() - (29 - i) * 86_400_000).toISOString().slice(0, 10),
    in_cents: i === 29 ? 5000 : 0,
    out_cents: i === 28 ? 1500 : 0,
  }))
  return { total_balance_cents: 123456, in_cents: 5000, out_cents: 1500, days }
}

export const handlers = [http.get('*/v1/dashboard', () => HttpResponse.json(dashboard()))]
