import { http, HttpResponse } from 'msw'
import type { components } from '../../schema'

type S = components['schemas']

const half = { stage: 'second_factor' } satisfies S['SessionState']
const full = { stage: 'full' } satisfies S['SessionState']

export const handlers = [
  http.post('*/v1/sessions', () => HttpResponse.json(half)),
  http.post('*/v1/sessions/current/second-factor', () => HttpResponse.json(full)),
  http.delete('*/v1/sessions/current', () => new HttpResponse(null, { status: 204 })),
]
