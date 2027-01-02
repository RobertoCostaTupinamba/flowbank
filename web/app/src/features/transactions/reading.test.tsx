// Histórico, transação e extrato.
import { act, screen } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { afterAll, afterEach, beforeAll, beforeEach, expect, it, vi } from 'vitest'
import { click, open, server, type, wait } from '../../test/app'
import { entry } from '../statement/mocks'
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

// Guarda os parâmetros de cada pedido.
function spy(path: string, reply: (query: URLSearchParams) => Response) {
  const asked: Record<string, string>[] = []
  server.use(
    http.get(path, ({ request }) => {
      const query = new URL(request.url).searchParams
      asked.push(Object.fromEntries(query))
      return reply(query)
    }),
  )
  return asked
}
const spyHistory = (reply: (query: URLSearchParams) => Response = () => page([transaction])) => spy('*/v1/transactions', reply)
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

const spyStatement = (reply: (query: URLSearchParams) => Response = () => page([entry])) => spy('*/v1/wallets/:walletId/statement', reply)
const statement = `/carteiras/${wallet.id}/extrato`
async function filter(from: string, to: string) {
  type('Data inicial', from)
  type('Data final', to)
  await click('Filtrar')
  await wait(10)
}
const period = () => [chosen('Data inicial'), chosen('Data final')]

it('extrato: o período vale ao filtrar e fica no endereço', async () => {
  const asked = spyStatement()
  const { router } = open(statement)
  await wait(10)
  expect(asked.at(-1)).toEqual({})
  asked.length = 0
  type('Data inicial', '2026-12-01')
  type('Data final', '2026-12-31')
  await wait(10)
  expect(asked).toEqual([])
  await click('Filtrar')
  await wait(10)
  expect(asked).toEqual([{ from: '2026-12-01', to: '2026-12-31' }])
  expect(router.state.location.search).toBe('?de=2026-12-01&ate=2026-12-31')
  await filter('2026-12-01', '')
  expect(asked.at(-1)).toEqual({ from: '2026-12-01' })
  expect(router.state.location.search).toBe('?de=2026-12-01')
})

it('extrato: voltar de uma transação mantém o período', async () => {
  const asked = spyStatement()
  const { router } = open(`${statement}?de=2026-12-01&ate=2026-12-31`)
  await wait(10)
  await click(/Bruno Fictício/, 'link')
  await wait(10)
  expect(router.state.location.pathname).toBe(`/transacoes/${id}`)
  asked.length = 0
  await act(() => router.navigate(-1))
  await wait(10)
  expect(period()).toEqual(['2026-12-01', '2026-12-31'])
  expect(asked.at(-1)).toEqual({ from: '2026-12-01', to: '2026-12-31' })
})

it('extrato: filtrar não enche o "voltar" do navegador', async () => {
  const { router } = open('/')
  await wait(10)
  await act(() => router.navigate(statement))
  await wait(10)
  await filter('2026-12-01', '')
  await filter('2026-12-02', '')
  await act(() => router.navigate(-1))
  expect(router.state.location.pathname).toBe('/')
})

it('extrato: mais páginas e a atualização seguem o período, e outro período recomeça', async () => {
  const asked = spyStatement((query) => (query.has('cursor') ? page([{ ...entry, transaction_id: 'x2' }]) : page([entry], 'c2')))
  open(`${statement}?de=2026-12-01`)
  await wait(10)
  await click('Carregar mais')
  await wait(10)
  expect(asked.at(-1)).toEqual({ from: '2026-12-01', cursor: 'c2' })
  asked.length = 0
  await filter('2026-12-01', '2026-12-25')
  expect(asked).toEqual([{ from: '2026-12-01', to: '2026-12-25' }])
  asked.length = 0
  await wait(15_000)
  expect(asked).toEqual([{ from: '2026-12-01', to: '2026-12-25' }])
})

it('extrato: o vazio diz quando é por causa do período', async () => {
  spyStatement(() => page([]))
  open(statement)
  await wait(10)
  expect(screen.getByRole('heading', { name: 'Nenhum lançamento nesta carteira' })).toBeTruthy()
  for (const [from, to] of [
    ['2026-12-01', ''],
    ['', '2026-12-01'],
  ] as const) {
    await filter(from, to)
    expect(screen.getByRole('heading', { name: 'Nenhum lançamento neste período' })).toBeTruthy()
  }
})

it.each(['2026-02-31', 'amanha', '0202-12-01'])('extrato: %s no endereço não filtra', async (day) => {
  const asked = spyStatement()
  open(`${statement}?de=${day}&ate=${day}`)
  await wait(10)
  expect(asked.at(-1)).toEqual({})
  expect(period()).toEqual(['', ''])
})

it('extrato: começo depois do fim avisa e não faz pedido', async () => {
  const asked = spyStatement()
  open(`${statement}?de=2026-12-31&ate=2026-12-01`)
  await wait(15_000)
  expect(asked).toEqual([])
  expect(screen.getByRole('alert').textContent).toBe('Escolha uma data inicial que não seja depois da final.')
  await filter('2026-12-01', '2026-12-31')
  expect(screen.queryByRole('alert')).toBeNull()
  expect(screen.getByRole('link', { name: /Bruno Fictício/ })).toBeTruthy()
})

it('extrato: ano incompleto não filtra', async () => {
  const asked = spyStatement()
  const { router } = open(`${statement}?de=2026-12-01`)
  await wait(10)
  asked.length = 0
  await filter('0202-12-01', '')
  expect(asked).toEqual([])
  expect(router.state.location.search).toBe('?de=2026-12-01')
})

it('extrato: ao voltar a outra entrada do extrato, os campos acompanham o endereço', async () => {
  const { router } = open(statement)
  await wait(10)
  // O link "Ir para o conteúdo" cria uma entrada a mais sem trocar de tela.
  await act(() => router.navigate(`${statement}#conteudo`))
  await filter('2026-12-20', '2026-12-31')
  await act(() => router.navigate(`${statement}?de=2026-12-20&ate=2026-12-31#conteudo`))
  await filter('2026-12-21', '2026-12-30')
  await act(() => router.navigate(-1))
  await wait(10)
  expect(period()).toEqual(['2026-12-20', '2026-12-31'])
  await act(() => router.navigate(-1))
  await wait(10)
  expect(period()).toEqual(['', ''])
})
