// A "regra para o frontend" de regras-financeiras.md, uma linha por linha da tabela.
import { setSessionUser } from '@flowbank/shared/session'
import { http, HttpResponse } from 'msw'
import { setupServer } from 'msw/node'
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { lookup, NotSaved, send } from './send'
import { listPending, savePending, type Pending } from './store'

const server = setupServer()
beforeAll(() => server.listen({ onUnhandledFrame: 'error' }))
afterAll(() => server.close())
beforeEach(() => localStorage.clear())
afterEach(() => {
  server.resetHandlers()
  vi.useRealTimers()
})

const user = 'ana'
let next = 0
const transfer = (): Pending => ({
  key: `019b5170-0a00-7000-8000-0000000000${10 + next++}`,
  route: '/transfers',
  body: { source_wallet_id: 'a', destination_wallet_id: 'b', amount_cents: 1500 },
  sentAt: 0,
})
const problem = (status: number, code: string) => () => HttpResponse.json({ status, code, title: code }, { status })

// Responde com `replies` em ordem (a última se repete) e anota o que chegou e o que já estava guardado.
function serve(path: string, ...replies: (() => Response)[]) {
  const seen: { key: string | null; stored: string[] }[] = []
  server.use(
    http.post(`*/v1${path}`, ({ request }) => {
      seen.push({ key: request.headers.get('Idempotency-Key'), stored: listPending(user).map((p) => p.key) })
      return replies[Math.min(seen.length, replies.length) - 1]!()
    }),
  )
  return seen
}
const settle = async (promise: Promise<unknown>) => {
  const outcome = promise.then(
    (value) => ({ value, error: undefined }),
    (error: unknown) => ({ value: undefined, error }),
  )
  await vi.advanceTimersByTimeAsync(10_000)
  return outcome
}

describe('envio com chave', () => {
  beforeEach(() => vi.useFakeTimers())

  it('grava a chave antes do envio e apaga com o resultado', async () => {
    const seen = serve('/transfers', () => HttpResponse.json({ id: 't1' }, { status: 201 }))
    const pending = transfer()
    expect((await settle(send(user, pending))).value).toEqual({ id: 't1' })
    expect(seen).toEqual([{ key: pending.key, stored: [pending.key] }])
    expect(listPending(user)).toEqual([])
  })

  it.each([
    [400, 'invalid_request'],
    [404, 'not_found'],
    [409, 'reversal_exists'],
    [422, 'insufficient_funds'],
    [403, 'second_factor_required'],
    [403, 'second_factor_too_new'],
    [403, 'cross_origin'],
  ])('%i %s é definitivo: não repete e apaga a pendência', async (status, code) => {
    const seen = serve('/transfers', problem(status, code))
    expect((await settle(send(user, transfer()))).error).toMatchObject({ code })
    expect(seen).toHaveLength(1)
    expect(listPending(user)).toEqual([])
  })

  it.each([
    [403, 'step_up_required'],
    [429, 'rate_limited'],
    [401, 'unauthenticated'],
  ])('%i %s mantém a pendência e não reenvia sozinho', async (status, code) => {
    const seen = serve('/transfers', problem(status, code))
    const pending = transfer()
    expect((await settle(send(user, pending))).error).toMatchObject({ code })
    expect(seen).toHaveLength(1)
    expect(listPending(user).map((p) => p.key)).toEqual([pending.key])
  })

  it.each([
    ['falha de rede', () => HttpResponse.error()],
    ['500', problem(500, 'internal_error')],
    ['503', problem(503, 'temporarily_unavailable')],
  ])('%s repete após 1, 2 e 4 s com a mesma chave e depois mantém', async (_name, reply) => {
    const seen = serve('/transfers', reply)
    const pending = transfer()
    const done = send(user, pending).catch((error: unknown) => error)
    await vi.advanceTimersByTimeAsync(0)
    for (const [wait, total] of [
      [999, 1],
      [1, 2],
      [1999, 2],
      [1, 3],
      [3999, 3],
      [1, 4],
      [60_000, 4],
    ] as const) {
      await vi.advanceTimersByTimeAsync(wait)
      expect(seen).toHaveLength(total)
    }
    await done
    expect(new Set(seen.map((s) => s.key))).toEqual(new Set([pending.key]))
    expect(listPending(user)).toHaveLength(1)
    // A hora guardada é a do último envio.
    expect(listPending(user)[0]!.sentAt).toBe(Date.now() - 60_000)
  })

  it('a repetição que conclui apaga a pendência', async () => {
    serve('/transfers', () => HttpResponse.error(), () => HttpResponse.json({ id: 't1' }, { status: 201 }))
    expect((await settle(send(user, transfer()))).value).toEqual({ id: 't1' })
    expect(listPending(user)).toEqual([])
  })

  it('o mesmo envio pedido duas vezes sai uma vez só', async () => {
    const seen = serve('/transfers', () => HttpResponse.json({ id: 't1' }, { status: 201 }))
    const pending = transfer()
    const first = send(user, pending)
    expect(send(user, pending)).toBe(first)
    await settle(first)
    expect(seen).toHaveLength(1)
  })

  it('outra pessoa entrou durante a espera: não repete', async () => {
    setSessionUser(user)
    const seen = serve('/transfers', () => HttpResponse.error())
    const done = send(user, transfer()).catch((error: unknown) => error)
    await vi.advanceTimersByTimeAsync(0)
    setSessionUser('bruno')
    await vi.advanceTimersByTimeAsync(10_000)
    expect(await done).toMatchObject({ code: 'no_response' })
    expect(seen).toHaveLength(1)
    expect(listPending(user)).toHaveLength(1)
  })

  it('armazenamento que recusa gravar: não envia', async () => {
    const seen = serve('/transfers', () => HttpResponse.json({ id: 't1' }, { status: 201 }))
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('cheio', 'QuotaExceededError')
    })
    expect((await settle(send(user, transfer()))).error).toBeInstanceOf(NotSaved)
    expect(seen).toHaveLength(0)
  })

  it('serve ao pedido de estorno, com o caminho dele', async () => {
    const seen = serve('/transactions/t9/reversal-requests', () => HttpResponse.json({ id: 'r1' }, { status: 201 }))
    const pending: Pending = { key: transfer().key, route: '/transactions/t9/reversal-requests', body: { reason: 'engano' }, sentAt: 0 }
    expect((await settle(send(user, pending))).value).toEqual({ id: 'r1' })
    expect(seen).toHaveLength(1)
  })
})

describe('consulta pela chave', () => {
  it.each([
    ['/transfers', '/transactions'],
    ['/deposits', '/deposits'],
    ['/transactions/t9/reversal-requests', '/reversal-requests'],
  ])('%s se consulta em %s', async (route, list) => {
    let asked = ''
    let items: unknown[] = []
    server.use(
      http.get(`*/v1${list}`, ({ request }) => {
        asked = new URL(request.url).searchParams.get('idempotency_key')!
        return HttpResponse.json({ items, next_cursor: null })
      }),
    )
    const pending = { ...transfer(), route } as Pending
    expect(await lookup(pending)).toBeNull()
    expect(asked).toBe(pending.key)
    items = [{ id: 'x' }]
    expect(await lookup(pending)).toEqual({ id: 'x' })
  })
})

describe('pendências guardadas', () => {
  it('são separadas por pessoa', () => {
    savePending('ana', transfer())
    expect(listPending('bruno')).toEqual([])
    expect(listPending('ana')).toHaveLength(1)
  })

  it.each(['{', '"texto"', 'null', '{"a":1}', '[null, 1, {"key": 2}, {"key":"k","route":"/x","body":{},"sentAt":1}]', '[{"key":"k","route":"/transfers","body":{"amount_cents":"10"},"sentAt":1}]'])(
    'conteúdo estragado %s é ignorado',
    (stored) => {
      localStorage.setItem('flowbank.pending.ana', stored)
      expect(listPending('ana')).toEqual([])
      savePending('ana', transfer())
      expect(listPending('ana')).toHaveLength(1)
    },
  )

  it('armazenamento bloqueado na leitura não derruba', () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new DOMException('bloqueado', 'SecurityError')
    })
    expect(listPending('ana')).toEqual([])
    expect(() => savePending('ana', transfer())).toThrow()
  })
})
