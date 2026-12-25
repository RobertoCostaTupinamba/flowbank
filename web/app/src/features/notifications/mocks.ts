import { http, HttpResponse } from 'msw'
import type { components } from '../../schema'

type S = components['schemas']

const notification = {
  id: '019b5170-0a00-7000-8000-000000000001',
  kind: 'transfer_received',
  transaction_id: '019b5170-0a00-7000-8000-000000000001',
  amount_cents: 1500,
  counterparty_label: 'Bruno Fictício',
  created_at: '2026-12-20T12:00:00Z',
  read_at: null,
} satisfies S['Notification']

export const handlers = [
  http.get('*/v1/notifications', () => HttpResponse.json({ items: [notification], next_cursor: null, unread_count: 1 })),
  http.post('*/v1/notifications/:notificationId/read', () => new HttpResponse(null, { status: 204 })),
]
