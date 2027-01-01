// Histórico, transação e extrato.
import { act, screen } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { afterAll, afterEach, beforeAll, beforeEach, expect, it, vi } from 'vitest'
import { click, open, server, type, wait } from '../../test/app'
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
    http.get('*/v1/transactions', () => HttpResponse.json({ status: 500, code: 'internal_error', title: 'Falhou.' }, { status: 500 })),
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
  for (const part of ['R$ 15,00', 'Recusada', 'limite diário', 'Principal', 'Bruno Fictício', 'Almoço', id]) expect(text()).toContain(part)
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

// Guarda os parâmetros de cada pedido do histórico.
function spyHistory(reply: (query: URLSearchParams) => Response = () => page([transaction])) {
  const asked: Record<string, string>[] = []
  server.use(
    http.get('*/v1/transactions', ({ request }) => {
      const query = new URL(request.url).searchParams
      asked.push(Object.fromEntries(query))
      return reply(query)
    }),
  )
  return asked
}
const chosen = (label: string) => screen.getByLabelText<HTMLSelectElement>(label).value
async function choose(label: string, value: string) {
  type(label, value)
  await wait(10)
}

it('histórico: os filtros se combinam e ficam no endereço', async () => {
  const asked = spyHistory()
  const { router } = open('/transacoes')
  await wait(10)
  expect(asked.at(-1)).toEqual({})
  await choose('Tipo', 'transfer')
  await choose('Situação', 'rejected')
  await choose('Carteira', wallet.id)
  expect(asked.at(-1)).toEqual({ wallet_id: wallet.id, type: 'transfer', status: 'rejected' })
  const address = () => Object.fromEntries(new URLSearchParams(router.state.location.search))
  expect(address()).toEqual({ carteira: wallet.id, tipo: 'transfer', situacao: 'rejected' })
  await choose('Tipo', '')
  expect(asked.at(-1)).toEqual({ wallet_id: wallet.id, status: 'rejected' })
  expect(address()).toEqual({ carteira: wallet.id, situacao: 'rejected' })
})

it('histórico: voltar de uma transação mantém os filtros', async () => {
  const asked = spyHistory()
  const { router } = open('/transacoes?tipo=transfer&situacao=completed')
  await wait(10)
  await click(/Bruno Fictício/, 'link')
  await wait(10)
  expect(router.state.location.pathname).toBe(`/transacoes/${id}`)
  asked.length = 0
  await act(() => router.navigate(-1))
  await wait(10)
  expect([chosen('Tipo'), chosen('Situação')]).toEqual(['transfer', 'completed'])
  expect(asked.at(-1)).toEqual({ type: 'transfer', status: 'completed' })
})

it('histórico: filtrar não enche o "voltar" do navegador', async () => {
  const { router } = open('/')
  await wait(10)
  await act(() => router.navigate('/transacoes'))
  await wait(10)
  await choose('Tipo', 'transfer')
  await choose('Situação', 'completed')
  await act(() => router.navigate(-1))
  expect(router.state.location.pathname).toBe('/')
})

it('histórico: o vazio diz quando é por causa dos filtros', async () => {
  spyHistory(() => page([]))
  open('/transacoes')
  await wait(10)
  expect(screen.getByRole('heading', { name: 'Nenhuma movimentação ainda' })).toBeTruthy()
  // Um filtro de cada vez: qualquer um dos três muda o texto.
  for (const [label, value] of [
    ['Tipo', 'deposit'],
    ['Situação', 'rejected'],
    ['Carteira', wallet.id],
  ] as const) {
    await choose(label, value)
    expect(screen.getByRole('heading', { name: 'Nenhuma movimentação com estes filtros' })).toBeTruthy()
    await choose(label, '')
    expect(screen.getByRole('heading', { name: 'Nenhuma movimentação ainda' })).toBeTruthy()
  }
})

it('histórico: valor desconhecido ou vazio no endereço não filtra', async () => {
  const asked = spyHistory()
  open('/transacoes?tipo=presente&situacao=constructor&carteira=')
  await wait(10)
  expect(asked.at(-1)).toEqual({})
  expect([chosen('Tipo'), chosen('Situação'), chosen('Carteira')]).toEqual(['', '', ''])
})

it('histórico: de uma carteira desconhecida se sai por "Todas"', async () => {
  spyHistory((query) =>
    query.has('wallet_id')
      ? HttpResponse.json({ status: 404, code: 'not_found', title: 'Não encontrado.' }, { status: 404 })
      : page([transaction]),
  )
  const unknown = '019b5170-0a00-7000-8000-0000000000ff'
  open(`/transacoes?carteira=${unknown}`)
  await wait(10)
  expect(screen.getByRole('alert').textContent).toContain('Não encontrado.')
  expect(chosen('Carteira')).toBe(unknown)
  expect(screen.getByRole('option', { name: 'Carteira escolhida' })).toBeTruthy()
  await choose('Carteira', '')
  expect(screen.queryByRole('alert')).toBeNull()
  expect(screen.getByRole('link', { name: /Bruno Fictício/ })).toBeTruthy()
})

it('histórico: mais páginas e a atualização seguem o filtro, e outro filtro recomeça', async () => {
  const asked = spyHistory((query) => (query.has('cursor') ? page([{ ...transaction, id: 'x2' }]) : page([transaction], 'c2')))
  open('/transacoes?tipo=transfer')
  await wait(10)
  await click('Carregar mais')
  await wait(10)
  expect(asked.at(-1)).toEqual({ type: 'transfer', cursor: 'c2' })
  asked.length = 0
  await choose('Situação', 'completed')
  expect(asked).toEqual([{ type: 'transfer', status: 'completed' }])
  asked.length = 0
  await wait(15_000)
  expect(asked).toEqual([{ type: 'transfer', status: 'completed' }])
  // De volta a um filtro já paginado, as páginas continuam e são buscadas de novo, com o cursor dele.
  asked.length = 0
  await choose('Situação', '')
  expect(asked).toEqual([{ type: 'transfer' }, { type: 'transfer', cursor: 'c2' }])
})
