import { http, HttpResponse } from 'msw'

export const handlers = [
  http.get('*/v1/me', () =>
    HttpResponse.json({ id: '019b5170-0a00-7000-8000-000000000001', email: 'admin@exemplo.test', display_name: 'Admin Fictício' }),
  ),
  http.put('*/v1/me/password', () => new HttpResponse(null, { status: 204 })),
  http.post('*/v1/sessions/current/step-up', () => HttpResponse.json({ stage: 'full' })),
]
