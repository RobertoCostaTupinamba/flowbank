// @vitest-environment node
import { delay, http, HttpResponse } from 'msw'
import { setupServer } from 'msw/node'
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import { createClient, REQUEST_TIMEOUT_MS } from './api'
import { ApiProblem } from './problem'

interface paths {
  '/me': {
    parameters: { query?: never; header?: never; path?: never; cookie?: never }
    get: {
      parameters: { query?: never; header?: never; path?: never; cookie?: never }
      responses: { 200: { headers: Record<string, unknown>; content: { 'application/json': { id: string } } } }
    }
  }
}

const url = 'http://flowbank.test/v1'
const server = setupServer()
beforeAll(() => server.listen({ onUnhandledFrame: 'error' }))
afterEach(() => server.resetHandlers())
afterAll(() => server.close())

const respond = (resolver: Parameters<typeof http.get>[1]) => server.use(http.get(`${url}/me`, resolver))
const failure = (timeoutMs?: number) =>
  createClient<paths>(url, timeoutMs)
    .GET('/me')
    .then(
      () => expect.unreachable('deveria falhar'),
      (error: unknown) => error as ApiProblem,
    )

describe('createClient', () => {
  it('devolve os dados tipados', async () => {
    respond(() => HttpResponse.json({ id: 'a' }))
    const { data } = await createClient<paths>(url).GET('/me')
    expect(data).toEqual({ id: 'a' })
  })

  it('lança ApiProblem com code, fields, transaction_id e Retry-After', async () => {
    respond(() =>
      HttpResponse.json(
        { title: 'Confira os campos.', status: 422, code: 'validation_failed', fields: { name: 'Obrigatório.' }, transaction_id: 't1' },
        { status: 422, headers: { 'Content-Type': 'application/problem+json', 'Retry-After': '7' } },
      ),
    )
    const problem = await failure()
    expect(problem).toBeInstanceOf(ApiProblem)
    expect(problem).toMatchObject({
      code: 'validation_failed',
      status: 422,
      message: 'Confira os campos.',
      fields: { name: 'Obrigatório.' },
      transactionId: 't1',
      retryAfter: 7,
    })
  })

  it('trata resposta de erro fora do formato como internal_error', async () => {
    respond(() => new HttpResponse('<html>bad gateway</html>', { status: 502 }))
    expect(await failure()).toMatchObject({ code: 'internal_error', status: 502, fields: {} })
  })

  it('trata falha de rede como no_response', async () => {
    respond(() => HttpResponse.error())
    expect(await failure()).toMatchObject({ code: 'no_response', status: 0 })
  })

  it('desiste depois do tempo máximo', async () => {
    respond(async () => {
      await delay(500)
      return HttpResponse.json({ id: 'a' })
    })
    expect(await failure(20)).toMatchObject({ code: 'no_response', status: 0 })
  })

  it('usa 15 s por padrão', async () => {
    const timeout = vi.spyOn(AbortSignal, 'timeout')
    respond(() => HttpResponse.json({ id: 'a' }))
    await createClient<paths>(url).GET('/me')
    expect(REQUEST_TIMEOUT_MS).toBe(15_000)
    expect(timeout).toHaveBeenCalledWith(15_000)
  })

  it('não transforma o cancelamento de quem chamou em problema', async () => {
    const controller = new AbortController()
    controller.abort()
    const error = await createClient<paths>(url)
      .GET('/me', { signal: controller.signal })
      .catch((e: unknown) => e)
    expect(error).toMatchObject({ name: 'AbortError' })
  })
})
