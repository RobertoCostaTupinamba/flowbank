import { screen } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { afterAll, afterEach, beforeAll, beforeEach, expect, it, vi } from 'vitest'
import { me } from '../features/auth/mocks'
import { transaction } from '../features/transactions/mocks'
import { click, open, server, wait } from '../test/app'
import { listPending, savePending, type Pending } from './store'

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
const pending = (sentAt = Date.now() - 60_000): Pending => ({
  key,
  route: '/transfers',
  body: { source_wallet_id: 'a', destination_wallet_id: 'b', amount_cents: 2500 },
  sentAt,
})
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
  savePending(me.id, pending())
  open('/carteiras')
  await wait(10)
  expect(screen.getByText('Transferência concluída')).toBeTruthy()
  expect(listPending(me.id)).toEqual([])
  expect(posts).toEqual([])
  await click('Fechar aviso')
  expect(screen.queryByText('Transferência concluída')).toBeNull()
})

it('lista vazia antes de 15 s mostra "Verificando"; depois pergunta, sem reenviar sozinho', async () => {
  const posts = serve()
  savePending(me.id, pending(Date.now() - 5_000))
  open('/carteiras')
  await wait(9_000)
  expect(screen.getByText(/Verificando se/)).toBeTruthy()
  expect(screen.queryByRole('button', { name: 'Enviar de novo' })).toBeNull()
  await wait(1_500)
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
  savePending(me.id, pending())
  open('/carteiras')
  expect(screen.queryByRole('button', { name: 'Desistir' })).toBeNull()
  await wait(10)
  await click('Desistir')
  expect(listPending(me.id)).toEqual([])
  expect(screen.queryByText(/Não encontramos/)).toBeNull()
})

it('consulta que falha oferece "Verificar"', async () => {
  let fail = true
  server.use(
    http.get('*/v1/transactions', () =>
      fail ? HttpResponse.error() : HttpResponse.json({ items: [transaction], next_cursor: null }),
    ),
  )
  savePending(me.id, pending())
  open('/carteiras')
  await wait(10)
  expect(screen.getByText(/Não sabemos se a operação foi concluída/)).toBeTruthy()
  fail = false
  await click('Verificar')
  await wait(10)
  expect(screen.getByText('Transferência concluída')).toBeTruthy()
})

it('401 na consulta mantém a pendência e pede para entrar', async () => {
  server.use(
    http.get('*/v1/transactions', () =>
      HttpResponse.json({ status: 401, code: 'unauthenticated', title: 'Entre.' }, { status: 401 }),
    ),
  )
  savePending(me.id, pending())
  open('/carteiras')
  await wait(10)
  expect(screen.getByRole('link', { name: 'Entrar de novo' })).toBeTruthy()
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
  savePending('outra-pessoa', pending())
  open('/carteiras')
  await wait(10)
  expect(screen.queryByRole('region', { name: 'Operações pendentes' })).toBeNull()
  expect(asked).toBe(0)
  expect(listPending('outra-pessoa')).toHaveLength(1)
})

it('pendência estragada não derruba a tela', async () => {
  localStorage.setItem(`flowbank.pending.${me.id}`, '{estragado')
  open('/carteiras')
  await wait(10)
  expect(screen.getByRole('heading', { level: 1, name: 'Carteiras' })).toBeTruthy()
  expect(screen.queryByRole('region', { name: 'Operações pendentes' })).toBeNull()
})
