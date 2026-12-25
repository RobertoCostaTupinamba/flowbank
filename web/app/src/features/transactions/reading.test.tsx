// Histórico, transação e extrato.
import { screen } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { afterAll, afterEach, beforeAll, beforeEach, expect, it, vi } from 'vitest'
import { click, open, server, wait } from '../../test/app'
import { wallet } from '../wallets/mocks'
import { transaction } from './mocks'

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

const id = transaction.id
const page = (items: unknown[], next_cursor: string | null = null) => HttpResponse.json({ items, next_cursor })
const text = () => screen.getByRole('main').textContent.replaceAll('\u00a0', ' ')

it('histórico: saída, entrada, entre carteiras e recusada, com mais páginas', async () => {
  const own = { kind: 'own_wallet', wallet_id: wallet.id, label: 'Principal' }
  const other = { kind: 'other_user', wallet_id: null, label: 'Carla Inventada' }
  server.use(
    http.get('*/v1/transactions', ({ request }) =>
      new URL(request.url).searchParams.get('cursor') === 'c2'
        ? page([{ ...transaction, id: 'x4', status: 'rejected', rejection_code: 'insufficient_funds' }])
        : page(
            [
              transaction,
              { ...transaction, id: 'x2', amount_cents: 200, source: other, destination: own },
              { ...transaction, id: 'x3', source: own, destination: { ...own, label: 'Reserva' } },
            ],
            'c2',
          ),
    ),
  )
  open('/transacoes')
  await wait(10)
  expect(screen.getByRole('link', { name: /Bruno Fictício.*- R\$\s15,00/ }).getAttribute('href')).toBe(`/transacoes/${id}`)
  expect(screen.getByRole('link', { name: /Carla Inventada.*\+ R\$\s2,00/ })).toBeTruthy()
  expect(screen.getByRole('link', { name: /Principal para Reserva/ })).toBeTruthy()
  await click('Carregar mais')
  await wait(10)
  expect(screen.getByRole('link', { name: /Recusada/ })).toBeTruthy()
  expect(screen.queryByRole('button', { name: 'Carregar mais' })).toBeNull()
})

it('histórico vazio e erro', async () => {
  server.use(http.get('*/v1/transactions', () => page([])))
  open('/transacoes')
  await wait(10)
  expect(screen.getByRole('heading', { name: 'Nenhuma movimentação ainda' })).toBeTruthy()
  server.use(
    http.get('*/v1/transactions', () =>
      HttpResponse.json({ status: 500, code: 'internal_error', title: 'Falhou.' }, { status: 500 }),
    ),
  )
  await wait(15_000)
  expect(screen.getByRole('alert').textContent).toContain('Falhou.')
})

it('transação: de, para, valor e motivo da recusa', async () => {
  server.use(
    http.get('*/v1/transactions/:id', () =>
      HttpResponse.json({ ...transaction, status: 'rejected', rejection_code: 'daily_limit_exceeded' }),
    ),
  )
  open(`/transacoes/${id}`)
  await wait(10)
  for (const part of ['R$ 15,00', 'Recusada', 'limite diário', 'Principal', 'Bruno Fictício', 'Almoço', id])
    expect(text()).toContain(part)
})

it('transação de outra pessoa mostra a resposta de "não existe"', async () => {
  server.use(
    http.get('*/v1/transactions/:id', () =>
      HttpResponse.json({ status: 404, code: 'not_found', title: 'Não encontrado.' }, { status: 404 }),
    ),
  )
  open(`/transacoes/${id}`)
  await wait(10)
  expect(screen.getByRole('alert').textContent).toContain('Não encontrado.')
})

it('extrato: valor com sinal e saldo depois de cada linha', async () => {
  open(`/carteiras/${wallet.id}/extrato`)
  await wait(10)
  expect(text()).toContain('- R$ 15,00')
  expect(text()).toContain('Saldo R$ 1.234,56')
  expect(text()).toContain('Principal')
  expect(screen.getByRole('link', { name: /Bruno Fictício/ }).getAttribute('href')).toBe(`/transacoes/${id}`)
})
