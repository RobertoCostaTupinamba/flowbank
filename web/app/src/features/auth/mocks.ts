import { http, HttpResponse } from 'msw'
import type { components } from '../../schema'

type S = components['schemas']

export const me = {
  id: '019b5170-0a00-7000-8000-000000000001',
  email: 'ana@exemplo.test',
  display_name: 'Ana Fictícia',
  second_factor_enabled: false,
  second_factor_trusted_at: null,
  recovery_codes_left: 0,
  daily_limit_cents: 500000,
  daily_used_cents: 1500,
  step_up_above_cents: 100000,
} satisfies S['Me']

const full = { stage: 'full' } satisfies S['SessionState']

export const handlers = [
  http.post('*/v1/users', () => HttpResponse.json(me, { status: 201 })),
  http.post('*/v1/sessions', () => HttpResponse.json(full)),
  http.post('*/v1/sessions/current/second-factor', () => HttpResponse.json(full)),
  http.delete('*/v1/sessions/current', () => new HttpResponse(null, { status: 204 })),
  http.get('*/v1/me', () => HttpResponse.json(me)),
]
