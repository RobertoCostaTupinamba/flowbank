import { http, HttpResponse } from 'msw'
import { me } from '../auth/mocks'

export const handlers = [http.put('*/v1/me/daily-limit', () => HttpResponse.json(me))]
