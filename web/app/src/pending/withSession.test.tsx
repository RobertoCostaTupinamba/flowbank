// As pendências com a sessão de verdade: App, SessionGate, rotas e telas reais, contra um servidor
// simulado que sabe quem está dentro.
import { act, fireEvent, render, screen } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { StrictMode } from 'react'
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { me as ana } from '../features/auth/mocks'
import { transaction } from '../features/transactions/mocks'
import { click, server, type, wait, walletB } from '../test/app'
import { listPending } from './store'

beforeAll(() => server.listen({ onUnhandledFrame: 'error' }))
afterAll(() => server.close())
beforeEach(() => {
  localStorage.clear()
  vi.useFakeTimers()
})
afterEach(() => {
  server.resetHandlers()
  vi.useRealTimers()
})

const bia = { ...ana, id: '019b5170-0a00-7000-8000-000000000099', email: 'bia@exemplo.test', display_name: 'Bia Outra' }
const problem = (status: number, code: string) => HttpResponse.json({ status, code, title: code }, { status })
const deposit = {
  id: '019b5170-0a00-7000-8000-0000000000d1',
  wallet_id: ana.id,
  amount_cents: 1500,
  status: 'requested',
  payment_url: null,
  transaction_id: null,
  created_at: '2026-12-20T12:00:00Z',
}

const operations = [
  {
    name: 'transferência',
    path: '/transferir',
    post: '*/v1/transfers',
    list: '*/v1/transactions',
    created: () => HttpResponse.json(transaction, { status: 201 }),
    record: transaction,
    done: 'Transferência concluída',
    async confirm(amount = '15,00') {
      type('Código da carteira de destino', walletB)
      await click('Continuar')
      await wait(10)
      type('Valor', amount)
      await click('Continuar')
      await click('Continuar')
      await click('Transferir')
    },
  },
  {
    name: 'depósito',
    path: '/depositos/novo',
    post: '*/v1/deposits',
    list: '*/v1/deposits',
    created: () => HttpResponse.json(deposit, { status: 202 }),
    record: deposit,
    done: 'Pedido de depósito recebido',
    async confirm(amount = '15,00') {
      type('Valor', amount)
      await click('Continuar')
      await click('Pedir depósito')
    },
  },
]
type Operation = (typeof operations)[number]

// `replies` respondem aos envios em ordem; a última se repete.
function serve(operation: Operation, ...replies: (() => Response)[]) {
  const state = { who: ana as typeof ana | null, posts: [] as (string | null)[], lookups: [] as string[], recorded: true, reloaded: false }
  server.use(
    http.get('*/v1/me', () => (state.who ? HttpResponse.json(state.who) : problem(401, 'unauthenticated'))),
    http.post('*/v1/sessions', async ({ request }) => {
      state.who = ((await request.json()) as { email: string }).email === ana.email ? ana : bia
      return HttpResponse.json({ stage: 'full' })
    }),
    http.delete('*/v1/sessions/current', () => {
      state.who = null
      return new HttpResponse(null, { status: 204 })
    }),
    http.post(operation.post, ({ request }) => {
      state.posts.push(request.headers.get('Idempotency-Key'))
      return state.who ? replies[Math.min(state.posts.length, replies.length) - 1]!() : problem(401, 'unauthenticated')
    }),
    http.get(operation.list, ({ request }) => {
      const key = new URL(request.url).searchParams.get('idempotency_key')
      if (key === null) return undefined
      state.lookups.push(`${state.who?.display_name}: ${key}`)
      return HttpResponse.json({ items: state.recorded ? [operation.record] : [], next_cursor: null })
    }),
  )
  return state
}

// Cada página carrega os módulos de novo, como um recarregamento: nada da memória da anterior sobra.
let close = () => {}
const reload = vi.fn()
async function openPage(path?: string) {
  close()
  if (path) window.history.replaceState(null, '', path)
  vi.resetModules()
  const { App } = await import('../App')
  close = render(
    <StrictMode>
      <App reload={reload} />
    </StrictMode>,
  ).unmount
  await wait(20)
}
async function signIn(email: string) {
  type('E-mail', email)
  type('Senha', 'uma senha qualquer 1')
  await click('Entrar')
  await wait(20)
}
const lost = () => HttpResponse.error()
const region = () => screen.queryByRole('region', { name: 'Operações pendentes' })

const endings: [string, (state: ReturnType<typeof serve>) => Promise<void>][] = [
  ['sair', () => click('Sair')],
  [
    'expirar',
    async (state) => {
      state.who = null // a repetição seguinte volta 401
    },
  ],
  [
    'outra pessoa entrar em outra aba',
    async (state) => {
      state.who = bia
      localStorage.setItem('flowbank.user', bia.id)
      act(() => void window.dispatchEvent(new StorageEvent('storage', { key: 'flowbank.user' })))
      expect(reload).toHaveBeenCalledOnce()
      expect(document.body.textContent).toBe('')
      await wait(5_000) // o recarregamento demora: a página antiga ainda está viva
      await openPage()
      state.reloaded = true
      // A Bia não vê, não consulta nem envia o que é da Ana.
      await click('Visão geral', 'link')
      expect(screen.getByText(/Bia Outra/)).toBeTruthy()
      await wait(20_000)
      expect(region()).toBeNull()
      expect(state.lookups).toEqual([])
      await click('Sair')
    },
  ],
]

describe.each(operations)('$name em curso', (operation) => {
  beforeEach(() => reload.mockClear())

  it.each(endings.flatMap(([name, end]) => [true, false].map((recorded) => [name, recorded, end] as const)))(
    '%s: fica com a dona, nada sai sozinho e, na volta, a consulta resolve (registrada: %s)',
    async (name, recorded, end) => {
      const state = serve(operation, lost, operation.created)
      state.recorded = recorded
      await openPage(operation.path)
      await operation.confirm()
      await wait(100)
      expect(state.posts).toHaveLength(1)
      const key = state.posts[0]!

      await end(state)
      await wait(20_000)
      // Ao expirar, a repetição em curso é que descobre: ela volta 401 e não há outra.
      const sent = name === 'expirar' ? 2 : 1
      expect(window.location.pathname).toBe('/entrar')
      expect(state.posts).toEqual(Array(sent).fill(key))
      expect(state.lookups).toEqual([])
      expect(listPending(ana.id).map((p) => p.key)).toEqual([key])

      await signIn(ana.email)
      if (recorded) expect(screen.getByText(operation.done)).toBeTruthy()
      else {
        // Página recarregada: os 15 s contam de quando ela viu a pendência. Na mesma página, já passaram.
        if (state.reloaded) {
          expect(screen.getByText(/Verificando se/)).toBeTruthy()
          await wait(15_100)
        }
        expect(screen.getByText('Não encontramos esta operação')).toBeTruthy()
      }
      await wait(20_000)
      expect(state.posts).toHaveLength(sent)
      expect(new Set(state.lookups)).toEqual(new Set([`${ana.display_name}: ${key}`]))
      expect(listPending(ana.id)).toHaveLength(recorded ? 0 : 1)
    },
  )
})

describe('transferência acima de R$ 1.000,00, com a pessoa saindo da janela para buscar o código', () => {
  const leave = () => act(() => void window.dispatchEvent(new Event('blur')))
  const comeBack = () => act(() => void window.dispatchEvent(new Event('focus')))
  const digits = () => screen.getByLabelText<HTMLInputElement>('Código de 6 dígitos')
  async function asked() {
    const state = serve(operations[0]!, () => problem(403, 'step_up_required'), operations[0]!.created)
    await openPage('/transferir')
    await operations[0]!.confirm('1.500,00')
    await wait(20)
    expect(screen.getByRole('dialog', { name: 'Confirme sua identidade' })).toBeTruthy()
    return state
  }

  it('na volta o diálogo e o que já foi digitado continuam, e sai um só pedido, com a mesma chave', async () => {
    const state = await asked()
    fireEvent.change(digits(), { target: { value: '12' } })
    leave()
    await wait(40_000)
    comeBack()
    await wait(100)
    expect(digits().value).toBe('12')
    expect(state.posts).toHaveLength(1)
    fireEvent.change(digits(), { target: { value: '123456' } })
    await click('Confirmar')
    await wait(100)
    expect(screen.getByRole('heading', { level: 1, name: 'Transferência concluída' })).toBeTruthy()
    expect(state.posts).toEqual([state.posts[0], state.posts[0]])
    expect(listPending(ana.id)).toEqual([])
  })

  it('código confirmado com a conferência da volta a caminho: o 401 do token antigo não derruba', async () => {
    const state = await asked()
    let release = () => {}
    const gate = new Promise<void>((resolve) => (release = resolve))
    let checks = 0
    server.use(
      http.get('*/v1/me', async () => {
        checks++
        await gate
        return problem(401, 'unauthenticated')
      }),
    )
    leave()
    comeBack()
    await wait(100)
    expect(checks).toBeGreaterThan(0)
    fireEvent.change(digits(), { target: { value: '123456' } })
    await click('Confirmar')
    await wait(20)
    server.use(http.get('*/v1/me', () => HttpResponse.json(ana)))
    release()
    await wait(500)
    expect(window.location.pathname).toBe('/transferir')
    expect(screen.getByRole('heading', { level: 1, name: 'Transferência concluída' })).toBeTruthy()
    expect(state.posts).toEqual([state.posts[0], state.posts[0]])
  })

  it('sessão que acabou enquanto ela estava fora: vai para Entrar, e a pendência fica', async () => {
    const state = await asked()
    leave()
    state.who = null
    await wait(5_000)
    comeBack()
    await wait(500)
    expect(window.location.pathname).toBe('/entrar')
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(state.posts).toHaveLength(1)
    expect(listPending(ana.id)).toHaveLength(1)
  })
})
