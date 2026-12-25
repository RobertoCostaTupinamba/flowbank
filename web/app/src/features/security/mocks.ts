import { http, HttpResponse } from 'msw'
import type { components } from '../../schema'

type S = components['schemas']

export const handlers = [
  http.post('*/v1/sessions/current/step-up', () => HttpResponse.json({ stage: 'full' })),
  http.delete('*/v1/sessions/others', () => new HttpResponse(null, { status: 204 })),
  http.put('*/v1/me/password', () => new HttpResponse(null, { status: 204 })),
  http.post('*/v1/me/second-factor', () =>
    HttpResponse.json({
      otpauth_uri: 'otpauth://totp/FlowBank:ana%40exemplo.test?secret=JBSWY3DPEHPK3PXP&issuer=FlowBank',
      secret: 'JBSWY3DPEHPK3PXP',
      expires_at: '2026-12-20T12:00:00Z',
    } satisfies S['SecondFactorSetup']),
  ),
  http.delete('*/v1/me/second-factor', () => new HttpResponse(null, { status: 204 })),
  http.post('*/v1/me/second-factor/confirm', () =>
    HttpResponse.json({ recovery_codes: Array.from({ length: 10 }, (_, i) => `FICT-CIO0-000${i}`) }),
  ),
]
