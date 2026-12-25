// @vitest-environment node
/// <reference types="node" />
// Falhas depois dos cabeçalhos, com um servidor HTTP de verdade: o POST pode já ter sido gravado.
import { createServer, type ServerResponse } from 'node:http'
import type { AddressInfo } from 'node:net'
import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { createClient } from './api'
import { ApiProblem } from './problem'

interface paths {
  '/things': {
    parameters: { query?: never; header?: never; path?: never; cookie?: never }
    post: {
      parameters: { query?: never; header?: never; path?: never; cookie?: never }
      responses: { 201: { headers: Record<string, unknown>; content: { 'application/json': { id: string } } } }
    }
  }
}

let reply: (response: ServerResponse) => void
const server = createServer((_request, response) => reply(response))
let url: string
beforeAll(async () => {
  await new Promise<void>((done) => server.listen(0, '127.0.0.1', done))
  url = `http://127.0.0.1:${(server.address() as AddressInfo).port}/v1`
})
afterAll(() => {
  server.closeAllConnections()
  server.close()
})

const post = (timeoutMs = 2000, signal?: AbortSignal) =>
  createClient<paths>(url, timeoutMs)
    .POST('/things', { signal })
    .then(
      (result) => result,
      (error: unknown) => error,
    )

// Manda cabeçalhos e o começo de um corpo que nunca termina.
const partial = (status: number, then: (response: ServerResponse) => void) => (response: ServerResponse) => {
  response.writeHead(status, { 'Content-Type': 'application/json', 'Content-Length': '100' })
  response.write('{"id":', () => then(response))
}
const full = (status: number, body: string) => (response: ServerResponse) => {
  response.writeHead(status, { 'Content-Type': 'application/json' })
  response.end(body)
}

describe('corpo que não chega inteiro', () => {
  it.each([
    ['2xx cortado', partial(201, (r) => setTimeout(() => r.destroy(), 20))],
    ['4xx cortado', partial(422, (r) => setTimeout(() => r.destroy(), 20))],
    ['2xx que não é JSON', full(201, '<html>')],
    ['2xx vazio', full(201, '')],
    ['2xx que não é um objeto', full(201, 'null')],
  ])('%s vira no_response', async (_name, handler) => {
    reply = handler
    const error = await post()
    expect(error).toBeInstanceOf(ApiProblem)
    expect(error).toMatchObject({ code: 'no_response', status: 0 })
  })

  it('prazo vencido no meio do corpo vira no_response', async () => {
    reply = partial(201, () => {})
    expect(await post(100)).toMatchObject({ name: 'ApiProblem', code: 'no_response' })
  })

  it.each([201, 422])('cancelar no meio do corpo de um %i continua sendo cancelamento', async (status) => {
    const controller = new AbortController()
    reply = partial(status, () => setTimeout(() => controller.abort(), 20))
    expect(await post(2000, controller.signal)).toMatchObject({ name: 'AbortError' })
  })

  it('204 continua válido', async () => {
    reply = (response) => response.writeHead(204).end()
    expect(await post()).toMatchObject({ data: undefined, response: { status: 204 } })
  })

  it('2xx inteiro chega com os dados', async () => {
    reply = full(201, '{"id":"a"}')
    expect(await post()).toMatchObject({ data: { id: 'a' } })
  })
})
