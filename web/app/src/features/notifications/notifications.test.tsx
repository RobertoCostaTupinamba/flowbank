import { screen } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { afterAll, afterEach, beforeAll, beforeEach, expect, it, vi } from 'vitest'
import { click, open, server, wait } from '../../test/app'
import { wallet } from '../wallets/mocks'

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

const notification = {
  id: 'n1',
  kind: 'transfer_received',
  transaction_id: 't1',
  amount_cents: 1500,
  counterparty_label: 'Bruno Fictício',
  created_at: '2026-12-20T12:00:00Z',
  read_at: null as string | null,
}
function serve(state: { items: (typeof notification)[] }) {
  server.use(
    http.get('*/v1/notifications', () =>
      HttpResponse.json({
        items: state.items,
        next_cursor: null,
        unread_count: state.items.filter((n) => !n.read_at).length,
      }),
    ),
    http.post('*/v1/notifications/:id/read', ({ params }) => {
      state.items = state.items.map((n) => (n.id === params.id ? { ...n, read_at: notification.created_at } : n))
      return new HttpResponse(null, { status: 204 })
    }),
  )
}

it('mostra o aviso, leva à transação e marca como lido', async () => {
  serve({ items: [notification] })
  open('/avisos')
  await wait(10)
  expect(screen.getByRole('main').textContent.replaceAll('\u00a0', ' ')).toContain('Você recebeu R$ 15,00 de Bruno Fictício')
  expect(screen.getByRole('link', { name: 'Ver transação' }).getAttribute('href')).toBe('/transacoes/t1')
  expect(screen.getByRole('link', { name: '1 aviso não lido' }).textContent).toBe('1 aviso')
  await click('Marcar como lido')
  await wait(10)
  expect(screen.queryByRole('button', { name: 'Marcar como lido' })).toBeNull()
  expect(screen.queryByRole('link', { name: /não lido/ })).toBeNull()
})

it.each([
  ['o saldo', '/transferir', '*/v1/wallets', { items: [wallet] }],
  ['o histórico', '/transacoes', '*/v1/transactions', { items: [], next_cursor: null }],
  ['o extrato', `/carteiras/${wallet.id}/extrato`, '*/v1/wallets/:id/statement', { items: [], next_cursor: null }],
])('aviso novo recarrega %s sem esperar a vez dele', async (_name, path, url, body) => {
  const state = { items: [] as (typeof notification)[] }
  serve(state)
  let calls = 0
  server.use(
    http.get(url, () => {
      calls++
      return HttpResponse.json(body)
    }),
  )
  open(path)
  await wait(10)
  await wait(15_000)
  const quiet = calls
  await wait(15_000)
  const perCycle = calls - quiet
  state.items = [notification]
  const before = calls
  await wait(15_000)
  expect(calls - before).toBe(perCycle + 1)
  expect(screen.getByRole('link', { name: '1 aviso não lido' })).toBeTruthy()
})
