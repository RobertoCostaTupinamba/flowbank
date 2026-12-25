import { http, HttpResponse } from 'msw'
import type { components } from '../../schema'

type S = components['schemas']

const alert = {
  id: '019b5170-0a00-7000-8000-000000000001',
  rule: 'many_transfers',
  user_id: '019b5170-0a00-7000-8000-000000000001',
  transaction_ids: ['019b5170-0a00-7000-8000-000000000001'],
  detected_at: '2026-12-20T12:00:00Z',
  status: 'open',
  resolved_by: null,
  resolution: null,
} satisfies S['Alert']

export const handlers = [
  http.get('*/v1/alerts', () => HttpResponse.json({ items: [alert], next_cursor: null })),
  http.post('*/v1/alerts/:alertId/resolve', () =>
    HttpResponse.json({ ...alert, status: 'dismissed', resolved_by: '019b5170-0a00-7000-8000-000000000001', resolution: 'Uso normal.' }),
  ),
]
