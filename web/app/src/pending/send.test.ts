// A "regra para o frontend" de regras-financeiras.md, uma linha por linha da tabela.
import { setSessionUser } from '@flowbank/shared/session'
import { http, HttpResponse } from 'msw'
import { setupServer } from 'msw/node'
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { transaction } from '../features/transactions/mocks'
import { storeFromOtherTab, walletB } from '../test/app'
import { lookup, NotSaved, send } from './send'
import { endSession } from './session'
import { createPending, listPending, markSent, removePending, StoredChanged, type Pending } from './store'

const server = setupServer()
beforeAll(() => server.listen({ onUnhandledFrame: 'error' }))
afterAll(() => server.close())
beforeEach(() => {
  localStorage.clear()
  setSessionUser(user)
  server.use(http.get('*/v1/me', () => HttpResponse.json({ id: user })))
})
afterEach(() => {
  server.resetHandlers()
  vi.useRealTimers()
})

const user = 'ana'
const walletA = '019b5170-0a00-7000-8000-0000000000a1'
const reversalOf = '019b5170-0a00-7000-8000-0000000000c3'
const body = { source_wallet_id: walletA, destination_wallet_id: walletB, amount_cents: 1500 }
const transfer = () => createPending(user, { route: '/transfers', body })
const created =
  (record: object = transaction, status = 201) =>
  () =>
    HttpResponse.json(record, { status })
const deposit = { id: 'd1', wallet_id: walletA, amount_cents: 1500, status: 'requested', created_at: '2026-12-20T12:00:00Z' }
const reversal = { id: 'r1', amount_cents: 1500, status: 'pending', created_at: '2026-12-20T12:00:00Z' }
const problem = (status: number, code: string) => () => HttpResponse.json({ status, code, title: code }, { status })

// Responde com `replies` em ordem (a última se repete) e anota o que chegou e o que já estava guardado.
function serve(path: string, ...replies: (() => Response)[]) {
  const seen: { key: string | null; sent: unknown; stored: unknown[]; at: number }[] = []
  server.use(
    http.post(`*/v1${path}`, async ({ request }) => {
      const at = Date.now()
      const stored = listPending(user).map((p) => ({ key: p.key, route: p.route, body: p.body }))
      seen.push({ key: request.headers.get('Idempotency-Key'), sent: await request.json(), stored, at })
      return replies[Math.min(seen.length, replies.length) - 1]!()
    }),
  )
  return seen
}
// Anda no relógio simulado dando voltas reais ao laço de eventos, de que a resposta simulada precisa.
const realSetTimeout = globalThis.setTimeout
async function pass(ms: number) {
  for (let left = ms; left > 0; left -= 100) {
    await new Promise((resolve) => realSetTimeout(resolve, 0))
    await vi.advanceTimersByTimeAsync(Math.min(left, 100))
  }
}
const settle = async (promise: Promise<unknown>) => {
  const outcome = promise.then(
    (value) => ({ value, error: undefined }),
    (error: unknown) => ({ value: undefined, error }),
  )
  await pass(10_000)
  return outcome
}

describe('envio com chave', () => {
  beforeEach(() => vi.useFakeTimers())

  it.each([
    ['/transfers', body, created()],
    ['/deposits', { wallet_id: walletA, amount_cents: 1500 }, created(deposit, 202)],
    [`/transactions/${reversalOf}/reversal-requests`, { reason: 'engano' }, created(reversal)],
  ] as const)('%s: chave, rota e corpo já estão guardados em cada envio, e o resultado apaga', async (route, sent, reply) => {
    const seen = serve(route, () => HttpResponse.error(), reply)
    const pending = createPending(user, { route, body: sent } as Parameters<typeof createPending>[1])
    expect((await settle(send(user, pending))).value).toBeTruthy()
    const once = { key: pending.key, sent, stored: [{ key: pending.key, route, body: sent }] }
    expect(seen).toMatchObject([once, once])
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
    const start = Date.now()
    expect((await settle(send(user, pending))).error).toBeTruthy()
    await pass(60_000)
    // Com folga: a rede simulada às vezes gasta 1 ms.
    expect(seen.map((s) => Math.round((s.at - start) / 100) * 100)).toEqual([0, 1000, 3000, 7000])
    expect(new Set(seen.map((s) => s.key))).toEqual(new Set([pending.key]))
    // A hora guardada é a do último envio.
    expect(listPending(user).map((p) => Math.round((p.sentAt - start) / 100) * 100)).toEqual([7000])
  })

  it('a repetição que conclui apaga a pendência', async () => {
    serve('/transfers', () => HttpResponse.error(), created())
    expect((await settle(send(user, transfer()))).value).toEqual(transaction)
    expect(listPending(user)).toEqual([])
  })

  it('o mesmo envio pedido duas vezes sai uma vez só', async () => {
    const seen = serve('/transfers', created())
    const pending = transfer()
    const first = send(user, pending)
    expect(send(user, pending)).toBe(first)
    await settle(first)
    expect(seen).toHaveLength(1)
  })

  // I1: só o status e os campos do contrato provam o resultado.
  it.each([
    ['204', '/transfers', () => new HttpResponse(null, { status: 204 })],
    ['200 com o registro', '/transfers', created(transaction, 200)],
    ['202 numa transferência', '/transfers', created(transaction, 202)],
    ['201 vazio', '/transfers', created({})],
    ['201 sem destino', '/transfers', created({ ...transaction, destination: undefined })],
    ['201 com data ilegível', '/transfers', created({ ...transaction, created_at: 'ontem' })],
    ['201 num depósito', '/deposits', created(deposit, 201)],
    ['202 num estorno', `/transactions/${reversalOf}/reversal-requests`, created(reversal, 202)],
  ] as const)('%s é resultado desconhecido: repete com a mesma chave e mantém', async (_name, route, reply) => {
    const seen = serve(route, reply)
    const intent = route === '/transfers' ? body : route === '/deposits' ? { wallet_id: walletA, amount_cents: 1500 } : { reason: 'engano' }
    const pending = createPending(user, { route, body: intent } as Parameters<typeof createPending>[1])
    expect((await settle(send(user, pending))).error).toMatchObject({ code: 'no_response' })
    expect(new Set(seen.map((s) => s.key))).toEqual(new Set([pending.key]))
    expect(seen).toHaveLength(4)
    expect(listPending(user)).toHaveLength(1)
  })

  describe('a sessão acabou', () => {
    const endings: [string, () => void][] = [
      ['saiu', () => setSessionUser(null)],
      ['outra pessoa entrou', () => setSessionUser('bruno')],
      [
        'saiu e a mesma pessoa entrou de novo',
        () => {
          // A área protegida sai da tela (PendingNotice chama endSession) e volta.
          setSessionUser(null)
          endSession()
          setSessionUser(user)
        },
      ],
      ['outra aba trocou de usuário e voltou', () => window.dispatchEvent(new StorageEvent('storage', { key: 'flowbank.user' }))],
    ]

    it.each(endings)('%s durante a espera: não repete e mantém', async (_name, end) => {
      const seen = serve('/transfers', () => HttpResponse.error(), created())
      const done = send(user, transfer()).catch((error: unknown) => error)
      await pass(500)
      end()
      await pass(10_000)
      expect(await done).toMatchObject({ code: 'unauthenticated' })
      expect(seen).toHaveLength(1)
      expect(listPending(user)).toHaveLength(1)
    })

    it.each(endings)('%s com o envio no ar: a resposta não apaga nada', async (_name, end) => {
      for (const reply of [created(), problem(404, 'not_found')]) {
        serve('/transfers', reply)
        const before = listPending(user).length
        const done = send(user, transfer()).catch((error: unknown) => error)
        end()
        await pass(10_000)
        expect(await done).toMatchObject({ code: 'unauthenticated' })
        expect(listPending(user)).toHaveLength(before + 1)
        setSessionUser(user)
      }
    })

    it.each([null, 'bruno'])('marcador %s: nem o primeiro envio sai', async (marker) => {
      const seen = serve('/transfers', created())
      setSessionUser(marker)
      expect((await settle(send(user, transfer()))).error).toMatchObject({ code: 'unauthenticated' })
      expect(seen).toHaveLength(0)
      expect(listPending(user)).toHaveLength(1)
    })

    it('quem entra de novo não acompanha o envio da sessão anterior', async () => {
      serve('/transfers', () => HttpResponse.error())
      const pending = transfer()
      const first = send(user, pending).catch(() => {})
      endSession()
      const second = send(user, pending).catch(() => {})
      expect(second).not.toBe(first)
      await pass(20_000)
    })
  })

  it.each([
    ['de outra pessoa', () => HttpResponse.json({ id: 'bruno' }), 'unauthenticated'],
    ['vencida', problem(401, 'unauthenticated'), 'unauthenticated'],
    ['sem resposta', () => HttpResponse.error(), 'no_response'],
    ['recusada', problem(404, 'not_found'), 'no_response'],
  ])('recusa definitiva com a sessão %s no GET /me: a pendência fica', async (_name, reply, code) => {
    serve('/transfers', problem(404, 'not_found'))
    server.use(http.get('*/v1/me', reply))
    expect((await settle(send(user, transfer()))).error).toMatchObject({ code })
    expect(listPending(user)).toHaveLength(1)
  })

  it('o GET /me que confirma a recusa sai depois da resposta', async () => {
    const order: string[] = []
    server.use(
      http.post('*/v1/transfers', () => {
        order.push('POST')
        return problem(422, 'insufficient_funds')()
      }),
      http.get('*/v1/me', () => {
        order.push('GET /me')
        return HttpResponse.json({ id: user })
      }),
    )
    await settle(send(user, transfer()))
    expect(order).toEqual(['POST', 'GET /me'])
  })

  it('outra aba enviou de novo a mesma chave: a recusa deste envio não apaga', async () => {
    const pending = transfer()
    serve('/transfers', () => {
      storeFromOtherTab(user, { ...pending, attempt: 'da outra aba' })
      return problem(403, 'second_factor_required')()
    })
    expect((await settle(send(user, pending))).error).toBeInstanceOf(StoredChanged)
    expect(listPending(user)).toHaveLength(1)
  })

  it('corpo guardado diferente do da tela: não envia nem sobrescreve', async () => {
    const seen = serve('/transfers', created())
    const pending = transfer()
    storeFromOtherTab(user, { ...pending, body: { ...body, amount_cents: 2000 } })
    expect((await settle(send(user, pending))).error).toBeInstanceOf(StoredChanged)
    expect(seen).toHaveLength(0)
    expect(listPending(user)[0]!.body).toMatchObject({ amount_cents: 2000 })
  })

  it('outra aba encerrou a operação durante a espera: não repete nem a recria', async () => {
    const seen = serve('/transfers', () => HttpResponse.error())
    const pending = transfer()
    const done = send(user, pending).catch((error: unknown) => error)
    await pass(500)
    removePending(user, pending.key)
    await pass(10_000)
    expect(await done).toBeInstanceOf(StoredChanged)
    expect(seen).toHaveLength(1)
    expect(listPending(user)).toEqual([])
  })

  it('armazenamento que recusa gravar: não envia', async () => {
    const seen = serve('/transfers', created())
    const pending = transfer()
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('cheio', 'QuotaExceededError')
    })
    expect((await settle(send(user, pending))).error).toBeInstanceOf(NotSaved)
    expect(seen).toHaveLength(0)
  })
})

describe('consulta pela chave', () => {
  it.each([
    ['/transfers', '/transactions', transaction],
    ['/deposits', '/deposits', deposit],
    [`/transactions/${reversalOf}/reversal-requests`, '/reversal-requests', reversal],
  ])('%s se consulta em %s', async (route, list, record) => {
    let asked = ''
    let answer: object = { items: [] }
    server.use(
      http.get(`*/v1${list}`, ({ request }) => {
        asked = new URL(request.url).searchParams.get('idempotency_key')!
        return HttpResponse.json(answer)
      }),
    )
    const pending = { ...transfer(), route } as Pending
    expect(await lookup(pending)).toBeNull()
    expect(asked).toBe(pending.key)
    answer = { items: [record] }
    expect(await lookup(pending)).toEqual(record)
    // Só uma lista vazia diz que não há registro.
    for (answer of [{}, { items: null }, { items: [{}] }]) await expect(lookup(pending)).rejects.toMatchObject({ code: 'no_response' })
  })
})

describe('pendências guardadas', () => {
  it('são separadas por pessoa', () => {
    transfer()
    expect(listPending('bruno')).toEqual([])
    expect(listPending(user)).toHaveLength(1)
  })

  it('duas abas gravando ou apagando ao mesmo tempo não perdem a chave uma da outra', () => {
    const native = Storage.prototype.setItem
    const other = '019b5170-0a00-7000-8000-0000000000b9'
    // B grava entre a leitura e a gravação de A.
    vi.spyOn(Storage.prototype, 'setItem').mockImplementationOnce(function (this: Storage, name, value) {
      storeFromOtherTab(user, { key: other })
      native.call(this, name, value)
    })
    const mine = transfer()
    expect(
      listPending(user)
        .map((p) => p.key)
        .sort(),
    ).toEqual([mine.key, other].sort())
    removePending(user, mine.key)
    expect(listPending(user).map((p) => p.key)).toEqual([other])
  })

  it.each([
    ['sem destino', { body: { ...body, destination_wallet_id: undefined } }],
    ['com carteira que não é código', { body: { ...body, source_wallet_id: 'a' } }],
    ['com valor em texto', { body: { ...body, amount_cents: '1500' } }],
    ['com valor zero', { body: { ...body, amount_cents: 0 } }],
    ['com valor negativo', { body: { ...body, amount_cents: -1 } }],
    ['com valor quebrado', { body: { ...body, amount_cents: 1.5 } }],
    ['com valor acima do limite', { body: { ...body, amount_cents: 100_000_001 } }],
    ['com descrição que não é texto', { body: { ...body, description: 3 } }],
    ['com descrição longa', { body: { ...body, description: 'a'.repeat(141) } }],
    ['de depósito acima do limite', { route: '/deposits', body: { wallet_id: walletA, amount_cents: 1_000_001 } }],
    ['de estorno sem motivo', { route: `/transactions/${reversalOf}/reversal-requests`, body: { reason: '' } }],
    ['de estorno sem transação', { route: '/transactions/t9/reversal-requests', body: { reason: 'x' } }],
    ['de rota desconhecida', { route: '/x' }],
    ['sem corpo', { body: undefined }],
    ['com hora que não é data', { sentAt: 1e300 }],
    ['sem identificação do envio', { attempt: undefined }],
    ['com chave que não é código', { key: 'k' }],
  ])('entrada %s é ignorada, e a válida ao lado fica', (_name, over) => {
    const good = transfer()
    storeFromOtherTab(user, over as object)
    expect(listPending(user).map((p) => p.key)).toEqual([good.key])
  })

  it.each(['{', '"texto"', 'null', '[]'])('conteúdo estragado %s é ignorado', (stored) => {
    const good = transfer()
    localStorage.setItem(`flowbank.pending.${user}.019b5170-0a00-7000-8000-0000000000aa`, stored)
    expect(listPending(user).map((p) => p.key)).toEqual([good.key])
  })

  it('o que não poderia ser lido de volta não é guardado', () => {
    expect(() => createPending(user, { route: '/transfers', body: { ...body, amount_cents: 0 } })).toThrow()
    expect(listPending(user)).toEqual([])
  })

  it('armazenamento bloqueado na leitura não derruba, e nada é enviado', () => {
    const pending = transfer()
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new DOMException('bloqueado', 'SecurityError')
    })
    expect(listPending(user)).toEqual([])
    expect(() => markSent(user, pending)).toThrow('bloqueado')
  })
})
