// A sessão parada, contra um servidor que a encerra 30 minutos depois do último pedido, como o de verdade.
import { onlineManager } from '@tanstack/react-query'
import { act, fireEvent, screen } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { listPending } from '../../pending/store'
import { click, open, server, type, wait, walletB } from '../../test/app'
import { me } from './mocks'

const SECOND = 1000
const MINUTE = 60 * SECOND
let seenAt: number
let requests: { path: string; at: number; status: number }[]
let start: number

beforeAll(() => server.listen({ onUnhandledFrame: 'error' }))
afterAll(() => server.close())
beforeEach(() => {
  localStorage.clear()
  vi.useFakeTimers()
  start = seenAt = Date.now()
  requests = []
  server.use(
    http.all('*/v1/*', ({ request }) => {
      const alive = Date.now() - seenAt <= 30 * MINUTE
      requests.push({ path: new URL(request.url).pathname.slice(3), at: Date.now() - start, status: alive ? 200 : 401 })
      if (!alive) return HttpResponse.json({ title: 'Sessão encerrada.', status: 401, code: 'unauthenticated' }, { status: 401 })
      seenAt = Date.now()
      return undefined
    }),
  )
})
afterEach(() => {
  server.resetHandlers()
  onlineManager.setOnline(true)
  vi.useRealTimers()
})

// Em passos curtos: a tela só se atualiza entre um e outro.
async function pass(ms: number) {
  for (let left = ms; left > 0; left -= 15 * SECOND) await wait(Math.min(left, 15 * SECOND))
}
const title = () => screen.queryByRole('heading', { level: 1 })?.textContent
const since = (ms: number) => requests.filter(({ at }) => at >= ms)
const key = () => fireEvent.keyDown(document.body, { key: 'a' })
function visible() {
  const body = document.body.cloneNode(true) as HTMLElement
  body.querySelectorAll('[hidden]').forEach((node) => node.remove())
  return body.textContent!
}

describe('sem interação', () => {
  it.each(['/', '/seguranca', '/depositos/019b5170-0a00-7000-8000-000000000001'])(
    '40 minutos em %s terminam em "Entrar", sem renovar a sessão',
    async (path) => {
      open(path)
      await pass(5 * MINUTE)
      expect(since(4 * MINUTE).length).toBeGreaterThan(5)
      await pass(35 * MINUTE)
      expect(title()).toBe('Entrar')
      expect(screen.getByRole('alert').textContent).toMatch(/Sua sessão terminou/)
      // Só a conferência do fim, que pergunta duas vezes, e já com a sessão vencida.
      expect(since(5 * MINUTE + 100).map(({ path, status }) => [path, status])).toEqual([
        ['/me', 401],
        ['/me', 401],
      ])
    },
  )

  it('a volta da rede não consulta, nem solta a consulta que esperava por ela', async () => {
    open('/')
    await pass(4 * MINUTE)
    act(() => onlineManager.setOnline(false))
    await pass(6 * MINUTE)
    act(() => onlineManager.setOnline(true))
    await pass(10 * MINUTE)
    expect(since(4 * MINUTE + 100)).toEqual([])
    act(() => void key())
    await wait(100)
    expect(since(20 * MINUTE).length).toBeGreaterThan(3)
  })

  it('o pedido de dinheiro sem resposta segue as tentativas e continua guardado', async () => {
    let posts = 0
    server.use(http.post('*/v1/transfers', () => (posts++, HttpResponse.error())))
    open('/transferir')
    await wait(100)
    type('Código da carteira de destino', walletB)
    await click('Continuar')
    await wait(10)
    type('Valor', '15,00')
    await click('Continuar')
    await click('Continuar')
    await click('Transferir')
    await pass(40 * MINUTE)
    expect(posts).toBe(4)
    expect(title()).toBe('Entrar')
    expect(listPending(me.id)).toHaveLength(1)
  })
})

describe('outra janela', () => {
  const otherWindow = () => {
    seenAt = Date.now()
    localStorage.setItem('flowbank.lastRequest', String(seenAt))
  }

  it('também parada, não se reveza com esta para manter a sessão', async () => {
    open('/')
    await pass(20 * MINUTE)
    otherWindow()
    await pass(30 * MINUTE)
    expect(since(5 * MINUTE + 100)).toEqual([])
    await pass(2 * MINUTE)
    expect(title()).toBe('Entrar')
    expect(since(5 * MINUTE + 100).map(({ status }) => status)).toEqual([401, 401])
  })

  it('em uso, mantém esta aberta', async () => {
    open('/')
    for (let i = 0; i < 8; i++) {
      await pass(10 * MINUTE)
      otherWindow()
    }
    expect(title()).toBe('Visão geral')
    expect(since(5 * MINUTE + 100)).toEqual([])
  })
})

describe('com interação', () => {
  it.each([
    ['teclado', () => key()],
    ['ponteiro', () => fireEvent.pointerMove(document.body)],
    ['toque', () => fireEvent.pointerDown(document.body)],
    ['rolagem', () => fireEvent.wheel(document.body)],
  ])('de vez em quando (%s), atualiza na hora, volta aos 15 s e ninguém é derrubado', async (_name, interact) => {
    open('/')
    for (let i = 1; i <= 4; i++) {
      await pass(20 * MINUTE)
      const before = requests.length
      act(() => void interact())
      // Mexer na tela que já estava à frente não a esconde: o toque ou a letra não se perdem.
      expect(visible()).toContain('1.234,56')
      await wait(100)
      const now = requests.length
      expect(
        requests
          .slice(before)
          .map(({ path }) => path)
          .sort(),
      ).toEqual(['/dashboard', '/me', '/notifications', '/transactions', '/wallets'])
      await wait(15 * SECOND)
      expect(requests.length).toBeGreaterThanOrEqual(now + 5)
    }
    expect(title()).toBe('Visão geral')
    expect(requests.every(({ status }) => status === 200)).toBe(true)
  })

  it('um formulário longo fica com o que foi digitado', async () => {
    open('/carteiras')
    await wait(100)
    const field = () => screen.getByLabelText<HTMLInputElement>('Nome da nova carteira')
    for (const letter of 'Viagem') {
      await pass(12 * MINUTE)
      field().focus()
      fireEvent.keyDown(field(), { key: letter })
      fireEvent.change(field(), { target: { value: field().value + letter } })
      await wait(100)
      expect(document.activeElement).toBe(field())
    }
    expect(field().value).toBe('Viagem')
    expect(requests.every(({ status }) => status === 200)).toBe(true)
  })
})

describe('volta da suspensão do computador, com a sessão vencida', () => {
  // Suspenso, o relógio anda e os temporizadores não.
  const sleep = () => vi.setSystemTime(Date.now() + 120 * MINUTE)

  it.each([
    ['sem ninguém mexer', () => {}, SECOND],
    ['com o ponteiro', () => fireEvent.pointerMove(document.body), 1],
    ['com a volta do foco', () => window.dispatchEvent(new Event('focus')), 1],
  ])('%s, o saldo some antes da resposta', async (_name, wake, ms) => {
    open('/')
    await pass(MINUTE + 5 * SECOND) // longe da próxima consulta automática
    expect(visible()).toContain('1.234,56')
    sleep()
    let answer!: () => void
    const held = new Promise<void>((resolve) => (answer = resolve))
    server.use(http.get('*/v1/me', () => held.then(() => undefined)))
    await act(async () => wake())
    await wait(ms)
    expect(visible()).not.toContain('1.234,56')
    answer()
    await wait(200)
    expect(title()).toBe('Entrar')
  })
})

it('voltar o foco para a janela parada confere a sessão antes de mostrar', async () => {
  open('/')
  await pass(20 * MINUTE)
  let answer!: () => void
  const held = new Promise<void>((resolve) => (answer = resolve))
  server.use(http.get('*/v1/me', () => held.then(() => undefined)))
  await act(async () => void window.dispatchEvent(new Event('focus')))
  await wait(1)
  expect(visible()).not.toContain('1.234,56')
  answer()
  await wait(200)
  expect(visible()).toContain('1.234,56')
})
