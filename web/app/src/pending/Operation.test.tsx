// Uma operação do formulário até o resultado, contra respostas atrasadas, outras abas e troca de sessão.
import { setSessionUser } from '@flowbank/shared/session'
import { act, fireEvent, screen } from '@testing-library/react'
import { delay, http, HttpResponse } from 'msw'
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { me } from '../features/auth/mocks'
import { transaction } from '../features/transactions/mocks'
import { click, open, server, storeFromOtherTab, type, wait, walletB } from '../test/app'
import { listPending } from './store'

beforeAll(() => server.listen({ onUnhandledFrame: 'error' }))
afterAll(() => server.close())
beforeEach(() => {
  localStorage.clear()
  vi.useFakeTimers()
})
afterEach(() => {
  server.resetHandlers()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

type Reply = () => Response | Promise<Response>
const lost: Reply = () => HttpResponse.error()
const created: Reply = () => HttpResponse.json(transaction, { status: 201 })
const empty: Reply = () => HttpResponse.json({ items: [] })
const found: Reply = () => HttpResponse.json({ items: [transaction] })
const problem = (status: number, code: string, headers?: Record<string, string>) => () =>
  HttpResponse.json({ status, code, title: code }, { status, headers })
const after = (ms: number, reply: Reply) => async () => {
  await delay(ms)
  return reply()
}

// Cada lista responde em ordem; a última resposta se repete.
function serve({ posts = [created], gets = [empty] }: { posts?: Reply[]; gets?: Reply[] }) {
  const seen = { posts: [] as { key: string | null; body: unknown }[], gets: 0 }
  server.use(
    http.post('*/v1/transfers', async ({ request }) => {
      seen.posts.push({ key: request.headers.get('Idempotency-Key'), body: await request.json() })
      return posts[Math.min(seen.posts.length, posts.length) - 1]!()
    }),
    http.get('*/v1/transactions', () => gets[Math.min(++seen.gets, gets.length) - 1]!()),
  )
  return seen
}
const heading = (name: string) => screen.getByRole('heading', { level: 1, name })
const button = (name: string | RegExp) => screen.queryByRole('button', { name })
async function transfer() {
  const view = open('/transferir')
  await wait(10)
  type('Código da carteira de destino', walletB)
  await click('Continuar')
  await wait(10)
  type('Valor', '15,00')
  await click('Continuar')
  await click('Continuar')
  await click('Transferir')
  await wait(10)
  return view
}
const meIs = (reply: Reply) => server.use(http.get('*/v1/me', () => reply()))
const someoneElse: Reply = () => HttpResponse.json({ ...me, id: '019b5170-0a00-7000-8000-0000000000ff', display_name: 'Caio' })

describe('quando "não foi registrada" vale', () => {
  it('uma consulta iniciada antes dos 15 s não conclui, mesmo que responda depois deles', async () => {
    // Último envio aos 7 s; "Verificar" aos 10 s; o vazio chega aos 25 s, já fora do prazo.
    const seen = serve({ posts: [lost], gets: [after(15_000 - 1, empty), after(5_000, found)] })
    await transfer()
    await wait(8_000)
    await click('Verificar')
    await wait(15_050)
    expect(seen.gets).toBe(2)
    expect(heading('Verificando')).toBeTruthy()
    expect(button('Desistir')).toBeNull()
    await wait(5_000)
    expect(heading('Transferência concluída')).toBeTruthy()
  })

  it.each([3_600_000, -3_600_000])('mudar o relógio em %i ms não antecipa nem atrasa a conclusão', async (shift) => {
    serve({ posts: [lost] })
    await transfer()
    await wait(8_000) // o último envio foi aos 7 s
    vi.setSystemTime(Date.now() + shift)
    await click('Verificar')
    await wait(13_800)
    expect(heading('Verificando')).toBeTruthy()
    await wait(400)
    expect(heading('Não encontramos esta operação')).toBeTruthy()
  })

  it('outro envio em outra aba invalida a conclusão', async () => {
    serve({})
    const pending = storeFromOtherTab(me.id)
    open('/carteiras')
    await wait(15_100)
    expect(button('Desistir')).toBeTruthy()
    act(() => void storeFromOtherTab(me.id, { ...pending, attempt: 'novo' }))
    expect(button('Desistir')).toBeNull()
    await wait(14_800)
    expect(screen.getByText(/Verificando se/)).toBeTruthy()
    await wait(400)
    expect(button('Desistir')).toBeTruthy()
  })

  it('"Desistir" confere o envio no toque, mesmo sem o evento da outra aba', async () => {
    serve({})
    const pending = storeFromOtherTab(me.id)
    open('/carteiras')
    await wait(15_100)
    localStorage.setItem(`flowbank.pending.${me.id}.${pending.key}`, JSON.stringify({ ...pending, attempt: 'novo' }))
    await click('Desistir')
    expect(listPending(me.id)).toHaveLength(1)
    expect(screen.getByText(/Verificando se/)).toBeTruthy()
  })

  it.each([
    ['de outra pessoa', someoneElse],
    ['vencida', problem(401, 'unauthenticated')],
    ['sem resposta', lost],
  ])('consulta vazia com a sessão %s no GET /me não conclui', async (_name, reply) => {
    serve({ posts: [lost] })
    await transfer()
    await wait(8_000)
    meIs(reply)
    await click('Verificar')
    await wait(14_500)
    expect(button('Desistir')).toBeNull()
    expect(screen.queryByText(/não foi registrada/)).toBeNull()
    expect(listPending(me.id)).toHaveLength(1)
  })
})

describe('resposta atrasada', () => {
  it('da primeira montagem do StrictMode não desfaz o resultado da segunda', async () => {
    // A segunda montagem encerra a sessão da primeira, cuja resposta chega vazia, depois da outra.
    // Quem conta é o fetch: a rede simulada pode entregar as duas fora de ordem.
    serve({ gets: [found] })
    const native = globalThis.fetch
    let lookups = 0
    vi.spyOn(globalThis, 'fetch').mockImplementation((input, init) =>
      (input as Request).url.includes('idempotency_key') && ++lookups === 1
        ? (after(500, empty)() as Promise<Response>)
        : native(input, init),
    )
    storeFromOtherTab(me.id)
    open('/carteiras')
    await wait(100)
    expect(screen.getByText('Transferência concluída')).toBeTruthy()
    await wait(60_000)
    expect(screen.getByText('Transferência concluída')).toBeTruthy()
  })

  it('de uma consulta que a pessoa deixou para trás, na mesma sessão, não agenda outra', async () => {
    const seen = serve({ posts: [lost], gets: [after(500, empty), empty] })
    const { router } = await transfer()
    await wait(8_000)
    await click('Verificar')
    await act(() => router.navigate('/carteiras'))
    await wait(60_000)
    expect(screen.getByText('Não encontramos esta operação')).toBeTruthy()
    // A deixada para trás, as duas da montagem do aviso no StrictMode e a que conclui, depois dos 15 s.
    expect(seen.gets).toBe(4)
  })

  it.each([
    ['vazia', empty],
    ['com o registro', found],
  ])('%s, depois de a área protegida sair: não agenda consulta nem apaga', async (_name, reply) => {
    const seen = serve({ gets: [after(500, reply)] })
    storeFromOtherTab(me.id)
    const { unmount } = open('/carteiras')
    await wait(100)
    const before = seen.gets
    unmount()
    await wait(60_000)
    expect(seen.gets).toBe(before)
    expect(listPending(me.id)).toHaveLength(1)
  })
})

describe('troca de sessão', () => {
  it('sair com a repetição em curso e entrar de novo: consulta, sem reenviar', async () => {
    const seen = serve({ posts: [lost, created], gets: [found] })
    const { unmount } = await transfer()
    expect(seen.posts).toHaveLength(1)
    unmount()
    setSessionUser(null)
    await wait(200)
    open('/carteiras')
    await wait(20_000)
    expect(seen.posts).toHaveLength(1)
    expect(screen.getByText('Transferência concluída')).toBeTruthy()
    expect(listPending(me.id)).toEqual([])
  })

  it.each([null, 'outra-pessoa'])('com o marcador em %s, "Enviar de novo" não envia', async (marker) => {
    const seen = serve({ posts: [lost] })
    await transfer()
    await wait(8_000)
    setSessionUser(marker)
    await click('Enviar de novo')
    await wait(10_000)
    expect(seen.posts).toHaveLength(4)
    expect(heading('Sua sessão terminou')).toBeTruthy()
    expect(listPending(me.id)).toHaveLength(1)
  })

  it('trocar de pessoa durante o código: nem o código nem o pedido saem', async () => {
    const seen = serve({ posts: [problem(403, 'step_up_required'), created] })
    let codes = 0
    server.use(http.post('*/v1/sessions/current/step-up', () => (codes++, HttpResponse.json({ stage: 'full' }))))
    await transfer()
    setSessionUser('outra-pessoa')
    fireEvent.change(screen.getByLabelText('Código de 6 dígitos'), { target: { value: '123456' } })
    await click('Confirmar')
    await wait(10_000)
    expect([codes, seen.posts.length]).toEqual([0, 1])
    expect(listPending(me.id)).toHaveLength(1)
  })

  it('trocar de pessoa enquanto o código é conferido: o pedido não sai', async () => {
    const seen = serve({ posts: [problem(403, 'step_up_required'), created] })
    server.use(
      http.post(
        '*/v1/sessions/current/step-up',
        after(500, () => HttpResponse.json({ stage: 'full' })),
      ),
    )
    await transfer()
    fireEvent.change(screen.getByLabelText('Código de 6 dígitos'), { target: { value: '123456' } })
    await click('Confirmar')
    setSessionUser('outra-pessoa')
    await wait(10_000)
    expect(seen.posts).toHaveLength(1)
    expect(listPending(me.id)).toHaveLength(1)
  })

  it('código respondido depois de sair e entrar de novo: o pedido não sai sozinho', async () => {
    const seen = serve({ posts: [problem(403, 'step_up_required'), created], gets: [empty] })
    server.use(
      http.post(
        '*/v1/sessions/current/step-up',
        after(5_000, () => HttpResponse.json({ stage: 'full' })),
      ),
    )
    const { router } = await transfer()
    fireEvent.change(screen.getByLabelText('Código de 6 dígitos'), { target: { value: '123456' } })
    await click('Confirmar')
    await act(() => router.navigate('/carteiras')) // o Voltar do navegador; o diálogo não deixa tocar em "Sair"
    await click('Sair')
    await wait(100)
    expect(router.state.location.pathname).toBe('/entrar')
    type('E-mail', me.email)
    type('Senha', 'a senha da ana 1')
    await click('Entrar')
    await wait(100)
    expect(screen.getByRole('region', { name: 'Operações pendentes' })).toBeTruthy()
    await wait(30_000)
    expect(seen.posts).toHaveLength(1)
    expect(listPending(me.id)).toHaveLength(1)
  })

  it('quando a pessoa muda, a operação sai da tela, a página recarrega e a pendência fica com a dona', async () => {
    const reload = vi.fn()
    vi.stubGlobal('location', { ...window.location, origin: window.location.origin, reload })
    const seen = serve({ posts: [problem(413, 'x')] })
    await transfer()
    expect(heading('Não sabemos se a operação foi concluída')).toBeTruthy()
    meIs(someoneElse)
    await wait(15_000) // atualização do /me
    expect(reload).toHaveBeenCalledOnce()
    expect(document.body.textContent).toBe('')
    expect(seen.posts).toHaveLength(1)
    expect(listPending(me.id)).toHaveLength(1)
    expect(Object.keys(localStorage).filter((name) => name.startsWith('flowbank.pending.'))).toHaveLength(1)
  })
})

describe('sair da tela com a resposta do código a caminho', () => {
  // O servidor troca o token ao aceitar o código; o navegador só conhece o novo quando a resposta chega.
  async function leaveWithCodeInFlight(reply: Reply) {
    const token = { valid: 0, cookie: 0 }
    const known = (then: Reply) => () => (token.cookie === token.valid ? then() : problem(401, 'unauthenticated')())
    let recorded = false
    const seen = serve({
      posts: [
        problem(403, 'step_up_required'),
        known(() => {
          recorded = reply === created
          return reply()
        }),
      ],
      gets: [known(() => (recorded ? found() : empty()))],
    })
    meIs(known(() => HttpResponse.json(me)))
    server.use(
      http.post('*/v1/sessions/current/step-up', async () => {
        token.valid++
        await delay(500)
        token.cookie = token.valid
        return HttpResponse.json({ stage: 'full' })
      }),
    )
    const { router } = await transfer()
    fireEvent.change(screen.getByLabelText('Código de 6 dígitos'), { target: { value: '123456' } })
    await click('Confirmar')
    await wait(50) // o servidor já trocou o token
    await act(() => router.navigate('/carteiras'))
    return seen
  }

  it('a consulta com o token antigo volta 401: o aviso pergunta de novo e mostra o resultado', async () => {
    const seen = await leaveWithCodeInFlight(created)
    for (let i = 0; i < 20; i++) {
      await wait(100)
      expect(screen.queryByText('Sua sessão terminou')).toBeNull()
    }
    expect(screen.getByText('Transferência concluída')).toBeTruthy()
    expect(seen.posts).toEqual([seen.posts[0], seen.posts[0]])
  })

  it('pedido recusado: o aviso mostra o motivo, sem guardar nada no navegador', async () => {
    const seen = await leaveWithCodeInFlight(problem(404, 'not_found'))
    await wait(1_000)
    for (let i = 0; i < 2; i++) {
      expect(screen.getByText('Transferência recusada')).toBeTruthy()
      expect(screen.getByRole('alert').textContent).toBe('not_found')
      expect(button(/Enviar de novo|Desistir|Verificar/)).toBeNull()
      await wait(30_000) // a consulta que estava marcada não desfaz o motivo
    }
    expect(seen.posts).toHaveLength(2)
    expect(Object.keys(localStorage)).toEqual(['flowbank.lastRequest', 'flowbank.user'])
    await click('Fechar aviso')
    expect(screen.queryByRole('region', { name: 'Operações pendentes' })).toBeNull()
  })

  it('pedido recusado aqui e guardado de novo por outra aba: a recusa deixa de ser a última palavra', async () => {
    const seen = await leaveWithCodeInFlight(problem(404, 'not_found'))
    await wait(1_000)
    expect(screen.getByText('Transferência recusada')).toBeTruthy()
    meIs(lost)
    await wait(30_000) // a consulta do aviso falha, e ele fica parado
    act(() => void storeFromOtherTab(me.id, { key: seen.posts[0]!.key! }))
    expect(screen.queryByText('Transferência recusada')).toBeNull()
    expect(screen.queryByText(/não foi registrada/)).toBeNull()
    // Encerrado lá: a recusa daqui, mais velha que o pedido de lá, não volta.
    act(() => {
      localStorage.removeItem(`flowbank.pending.${me.id}.${seen.posts[0]!.key}`)
      window.dispatchEvent(new StorageEvent('storage'))
    })
    expect(screen.queryByText('Transferência recusada')).toBeNull()
    expect(screen.getByText('Não sabemos se a operação foi concluída')).toBeTruthy()
    expect(button('Verificar')).toBeTruthy()
  })
})

describe('o pedido guardado mudou', () => {
  it('corpo diferente do da tela: não envia, consulta, e só deixa encerrar', async () => {
    const seen = serve({ posts: [lost] })
    await transfer()
    await wait(8_000)
    const [stored] = listPending(me.id)
    act(() => void storeFromOtherTab(me.id, { ...stored!, body: { ...stored!.body, amount_cents: 2000 } }))
    await click('Enviar de novo')
    await wait(10)
    expect(seen.posts).toHaveLength(4)
    expect(seen.gets).toBeGreaterThan(0)
    await wait(15_100)
    expect(heading('Não encontramos esta operação')).toBeTruthy()
    expect(button('Enviar de novo')).toBeNull()
    expect(listPending(me.id)[0]!.body).toMatchObject({ amount_cents: 2000 })
    await click('Nova transferência')
    expect(listPending(me.id)).toEqual([])
  })

  it('encerrado em outra aba: o aviso aberto aqui não o recria', async () => {
    const seen = serve({})
    const { key } = storeFromOtherTab(me.id)
    open('/carteiras')
    await wait(15_100)
    act(() => {
      localStorage.removeItem(`flowbank.pending.${me.id}.${key}`)
      window.dispatchEvent(new StorageEvent('storage'))
    })
    await wait(15_100)
    expect(button('Enviar de novo')).toBeNull()
    await click('Fechar aviso')
    expect(seen.posts).toEqual([])
    expect(listPending(me.id)).toEqual([])
    expect(screen.queryByRole('region', { name: 'Operações pendentes' })).toBeNull()
  })
})

describe('regra para o frontend, com a tela montada', () => {
  it.each([
    ['204', () => new HttpResponse(null, { status: 204 })],
    ['200 inesperado', () => HttpResponse.json({ ok: true })],
    ['201 incompleto', () => HttpResponse.json({ id: 't1' }, { status: 201 })],
  ])('%s não é sucesso nem derruba a tela: mantém a chave e deixa consultar', async (_name, reply) => {
    serve({ posts: [reply], gets: [found] })
    await transfer()
    await wait(8_000)
    expect(heading('Não sabemos se a operação foi concluída')).toBeTruthy()
    expect(listPending(me.id)).toHaveLength(1)
    await click('Verificar')
    await wait(10)
    expect(heading('Transferência concluída')).toBeTruthy()
  })

  it('429 ao digitar o código: mantém a pendência, mostra o tempo e não envia sozinho', async () => {
    const seen = serve({ posts: [problem(403, 'step_up_required'), created] })
    server.use(http.post('*/v1/sessions/current/step-up', problem(429, 'rate_limited', { 'Retry-After': '30' })))
    await transfer()
    fireEvent.change(screen.getByLabelText('Código de 6 dígitos'), { target: { value: '123456' } })
    await click('Confirmar')
    await wait(10)
    expect(screen.getByText(/Espere 30 s/)).toBeTruthy()
    await wait(60_000)
    expect(seen.posts).toHaveLength(1)
    expect(listPending(me.id).map((p) => p.key)).toEqual([seen.posts[0]!.key])
  })

  it('15 s sem resposta contam como falha: repete com a mesma chave até 3 vezes', async () => {
    // O AbortSignal.timeout do navegador não segue o relógio simulado.
    vi.spyOn(AbortSignal, 'timeout').mockImplementation((ms) => {
      const controller = new AbortController()
      setTimeout(() => controller.abort(new DOMException('', 'TimeoutError')), ms)
      return controller.signal
    })
    const seen = serve({ posts: [after(3_600_000, created)] })
    await transfer()
    for (const [ms, total] of [
      [14_900, 1],
      [1_300, 2], // 15 + 1
      [17_000, 3], // 15 + 2
      [19_000, 4], // 15 + 4
    ] as const) {
      await wait(ms)
      expect(seen.posts).toHaveLength(total)
    }
    expect(heading('Enviando')).toBeTruthy()
    await wait(15_100)
    expect(heading('Não sabemos se a operação foi concluída')).toBeTruthy()
    expect(new Set(seen.posts.map((p) => p.key)).size).toBe(1)
    expect(listPending(me.id)).toHaveLength(1)
  })

  it('resposta perdida e depois 401: a anterior pode ter valido, então a pendência fica', async () => {
    const seen = serve({ posts: [lost, problem(401, 'unauthenticated')] })
    await transfer()
    await wait(8_000)
    expect(seen.posts).toHaveLength(2)
    expect(heading('Sua sessão terminou')).toBeTruthy()
    expect(listPending(me.id)).toHaveLength(1)
  })

  it('chave já usada com outro pedido: encerra sem enviar de novo', async () => {
    const seen = serve({ posts: [lost, problem(422, 'idempotency_key_reused')] })
    await transfer()
    await wait(8_000)
    expect(seen.posts).toHaveLength(2)
    expect(seen.posts[1]).toEqual(seen.posts[0])
    expect(heading('Transferência recusada')).toBeTruthy()
    expect(listPending(me.id)).toEqual([])
  })
})
