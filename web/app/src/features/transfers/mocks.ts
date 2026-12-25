import { http, HttpResponse } from 'msw'
import { transaction } from '../transactions/mocks'

export const handlers = [http.post('*/v1/transfers', () => HttpResponse.json(transaction, { status: 201 }))]
