import { act, screen, within } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { afterAll, afterEach, beforeAll, beforeEach, expect, it, vi } from 'vitest'
import { me } from '../features/auth/mocks'
import { transaction } from '../features/transactions/mocks'
import { wallet } from '../features/wallets/mocks'
import { click, open, server, storeFromOtherTab, wait } from '../test/app'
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

const key = '019b5170-0a00-7000-8000-0000000000aa'
// Consulta pela chave devolve `items`; todo POST é contado.
function serve(items: () => unknown[] = () => []) {
  const posts: (string | null)[] = []
  server.use(
    http.get('*/v1/transactions', () => HttpResponse.json({ items: items(), next_cursor: null })),
    http.post('*/v1/transfers', ({ request }) => {
      posts.push(request.headers.get('Idempotency-Key'))
      return HttpResponse.json(transaction, { status: 201 })
    }),
  )
  return posts
}

it('reabrir o app consulta a pendência; encontrou, mostra o resultado e apaga', async () => {
  const posts = serve(() => [transaction])
  storeFromOtherTab(me.id)
  open('/carteiras')
  await wait(10)
  expect(screen.getByText('Transferência concluída')).toBeTruthy()
  expect(listPending(me.id)).toEqual([])
  expect(posts).toEqual([])
  await click('Fechar aviso')
  expect(screen.queryByText('Transferência concluída')).toBeNull()
})

it('ao reabrir, a lista vazia só vale 15 s depois de a página ver a pendência; nunca reenvia sozinho', async () => {
  const posts = serve()
  let asked = 0
  server.use(
    http.get('*/v1/transactions', () => {
      asked++
      return HttpResponse.json({ items: [] })
    }),
  )
  // A hora guardada não decide: o relógio pode ter mudado desde o envio.
  storeFromOtherTab(me.id, { sentAt: Date.now() - 3_600_000 })
  open('/carteiras')
  await wait(14_900)
  expect(screen.getByText(/Verificando se/)).toBeTruthy()
  expect(screen.queryByRole('button', { name: /Enviar de novo|Desistir/ })).toBeNull()
  const before = asked
  await wait(200)
  expect(asked).toBe(before + 1)
  expect(screen.getByText(/Não encontramos/)).toBeTruthy()
  await wait(60_000)
  expect(posts).toEqual([])
  await click('Enviar de novo')
  await wait(10)
  expect(posts).toEqual([key])
  expect(screen.getByText('Transferência concluída')).toBeTruthy()
})

it('desistir apaga, e só é oferecido depois de consultar', async () => {
  serve()
  storeFromOtherTab(me.id)
  open('/carteiras')
  expect(screen.queryByRole('button', { name: 'Desistir' })).toBeNull()
  await wait(15_100)
  await click('Desistir')
  expect(listPending(me.id)).toEqual([])
  expect(screen.queryByRole('region', { name: 'Operações pendentes' })).toBeNull()
})

it('dois avisos de mesmo valor se distinguem, e cada um envia o seu', async () => {
  const bodies: unknown[] = []
  const wallets = [wallet, { ...wallet, id: '019b5170-0a00-7000-8000-0000000000a9', name: 'Reserva' }]
  serve()
  server.use(
    http.get('*/v1/wallets', () => HttpResponse.json({ items: wallets })),
    http.post('*/v1/transfers', async ({ request }) => {
      bodies.push(await request.json())
      return HttpResponse.json(transaction, { status: 201 })
    }),
  )
  const to = (n: number) => `019b5170-0a00-7000-8000-0000000000b${n}`
  storeFromOtherTab(me.id, {
    sentAt: Date.parse('2026-12-25T13:00:00Z'),
    body: { source_wallet_id: wallets[0]!.id, destination_wallet_id: to(1), amount_cents: 1500, description: 'Almoço' },
  })
  const second = storeFromOtherTab(me.id, {
    key: key.replace('aa', 'ab'),
    sentAt: Date.parse('2026-12-25T13:05:00Z'),
    body: { source_wallet_id: wallets[1]!.id, destination_wallet_id: to(2), amount_cents: 1500 },
  })
  open('/carteiras')
  await wait(15_100)
  const cards = screen.getAllByText('Não encontramos esta operação').map((title) => title.parentElement!)
  expect(cards).toHaveLength(2)
  for (const [card, texts] of [
    [cards[0]!, ['De Principal', to(1), 'Almoço', '10:00']],
    [cards[1]!, ['De Reserva', to(2), '10:05']],
  ] as const)
    for (const text of texts) expect(card.textContent).toContain(text)
  const again = within(cards[1]!).getByRole('button', { name: 'Enviar de novo' })
  // Quem ouve só o botão também sabe de qual pedido é.
  expect(document.getElementById(again.getAttribute('aria-describedby')!)!.textContent).toContain(to(2))
  await act(async () => again.click())
  await wait(10)
  expect(bodies).toEqual([second.body])
  expect(listPending(me.id).map((p) => p.key)).toEqual([key])
})

it('consulta que falha oferece "Verificar"', async () => {
  let fail = true
  server.use(
    http.get('*/v1/transactions', () => (fail ? HttpResponse.error() : HttpResponse.json({ items: [transaction], next_cursor: null }))),
  )
  storeFromOtherTab(me.id)
  open('/carteiras')
  await wait(10)
  expect(screen.getByText(/Não sabemos se a operação foi concluída/)).toBeTruthy()
  fail = false
  await click('Verificar')
  await wait(10)
  expect(screen.getByText('Transferência concluída')).toBeTruthy()
})

const unauthenticated = () => HttpResponse.json({ status: 401, code: 'unauthenticated', title: 'Entre.' }, { status: 401 })

it('401 na consulta com a sessão valendo: pergunta só mais uma vez e não diz que ela terminou', async () => {
  let asked = 0
  server.use(http.get('*/v1/transactions', () => (asked++, unauthenticated())))
  storeFromOtherTab(me.id)
  open('/carteiras')
  await wait(60_000)
  // Uma da primeira montagem do StrictMode; da segunda, a consulta e a repetição.
  expect(asked).toBe(3)
  expect(screen.queryByText('Sua sessão terminou')).toBeNull()
  expect(screen.getByText('Não sabemos se a operação foi concluída')).toBeTruthy()
  expect(screen.getByRole('button', { name: 'Verificar' })).toBeTruthy()
  expect(listPending(me.id)).toHaveLength(1)
})

it('401 na consulta com a sessão encerrada: pede para entrar e mantém a pendência', async () => {
  storeFromOtherTab(me.id)
  server.use(
    http.get('*/v1/transactions', () => {
      server.use(http.get('*/v1/me', unauthenticated))
      return unauthenticated()
    }),
  )
  open('/carteiras')
  await wait(500)
  expect(screen.getByRole('heading', { level: 1, name: 'Entrar' })).toBeTruthy()
  expect(listPending(me.id)).toHaveLength(1)
})

it('pendência de outra pessoa não aparece nem é consultada', async () => {
  let asked = 0
  server.use(
    http.get('*/v1/transactions', () => {
      asked++
      return HttpResponse.json({ items: [], next_cursor: null })
    }),
  )
  storeFromOtherTab('outra-pessoa')
  open('/carteiras')
  await wait(10)
  expect(screen.queryByRole('region', { name: 'Operações pendentes' })).toBeNull()
  expect(asked).toBe(0)
  expect(listPending('outra-pessoa')).toHaveLength(1)
})

it('pendência estragada não derruba a tela', async () => {
  localStorage.setItem(`flowbank.pending.${me.id}.${key}`, '{estragado')
  open('/carteiras')
  await wait(10)
  expect(screen.getByRole('heading', { level: 1, name: 'Carteiras' })).toBeTruthy()
  expect(screen.queryByRole('region', { name: 'Operações pendentes' })).toBeNull()
})
