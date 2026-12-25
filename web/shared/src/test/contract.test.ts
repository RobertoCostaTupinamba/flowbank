// @vitest-environment node
import { http, HttpResponse } from 'msw'
import { describe, expect, it } from 'vitest'
import { readContract } from './contract'

const { operations, check } = readContract(`
paths:
  /things/{id}:
    get:
      operationId: getThing
      responses:
        '200':
          content:
            application/json:
              schema: { type: object, required: [id, n], properties: { id: { type: string, format: uuid }, n: { type: integer } } }
`)

describe('conferência de contrato', () => {
  it.each([
    [[], 'getThing: sem mock'],
    [[http.get('*/v1/things/:id', () => HttpResponse.json({ id: 'x', n: 1.5 }))], 'não é uuid'],
    [[http.get('*/v1/things/:id', () => HttpResponse.json({}))], 'getThing.n: ausente'],
  ])('acusa o mock ruim', async (handlers, message) => {
    expect((await check(handlers, operations[0]!)).join()).toContain(message)
  })
})
