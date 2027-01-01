import { screen, within } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { expect, it } from 'vitest'
import { me } from '../auth/mocks'
import { open, problem, setup } from '../auth/testing'
import type { components } from '../../schema'

type Transaction = components['schemas']['Transaction']
type Party = components['schemas']['Party']

const server = setup()
const text = (node: HTMLElement) => node.textContent!.replace(/\u00a0/g, ' ')

const own = (label: string): Party => ({ kind: 'own_wallet', wallet_id: '019b5170-0a00-7000-8000-000000000001', label })
const other = (label: string): Party => ({ kind: 'other_user', wallet_id: null, label })
const provider: Party = { kind: 'provider', wallet_id: null, label: 'Provedor de pagamentos' }
const item = (n: number, type: Transaction['type'], source: Party, destination: Party, extra: Partial<Transaction> = {}): Transaction => ({
  id: `019b5170-0a00-7000-8000-00000000010${n}`,
  type,
  status: 'completed',
  rejection_code: null,
  amount_cents: 1000 * n,
  source,
  destination,
  description: null,
  reverses_transaction_id: null,
  reversed_by_transaction_id: null,
  reversal_requestable: false,
  created_at: '2026-12-20T17:20:00Z',
  ...extra,
})
const list = (items: Transaction[]) => server.use(http.get('*/v1/transactions', () => HttpResponse.json({ items, next_cursor: null })))
const rows = async () => within(await screen.findByRole('list', { name: 'Últimos movimentos' })).getAllByRole('listitem')

it('mostra saudação, saldo, atalhos e o resumo de 30 dias', async () => {
  open('/')
  await screen.findByText('R$ 1.234,56')
  const main = screen.getByRole('main')
  expect(text(main)).toContain('Olá, Ana Fictícia')
  await screen.findByText(/Em 30 dias/)
  expect(text(main)).toContain('Em 30 dias entraram R$ 50,00 e saíram R$ 15,00.')
  expect(screen.getByRole('link', { name: 'Extrato' }).getAttribute('href')).toBe('/carteiras/019b5170-0a00-7000-8000-000000000001/extrato')
})

const fromNow = (hours: number) => new Date(Date.now() + hours * 3_600_000).toISOString()
const without = { second_factor_enabled: false, second_factor_trusted_at: null }
const recentFactor = { second_factor_enabled: true, second_factor_trusted_at: fromNow(1) }
const oldFactor = { second_factor_enabled: true, second_factor_trusted_at: fromNow(-1) }
it.each([
  ['sem segundo fator', without, 1_500, 'ainda restam R$ 985,00', /Sem o segundo fator, o teto é R\$ 1\.000,00 por dia\./],
  [
    'com ele há menos de 24 horas',
    recentFactor,
    1_500,
    'ainda restam R$ 985,00',
    /Segundo fator recente: o teto é R\$ 1\.000,00 por dia até \d\d\/.+\d\d:\d\d\./,
  ],
  ['com ele há mais de 24 horas', oldFactor, 1_500, 'ainda restam R$ 4.985,00', null],
  ['com o teto já passado', without, 150_000, 'ainda restam R$ 0,00', /Sem o segundo fator/],
  ['com o limite diário menor que o teto', { ...without, daily_limit_cents: 50_000 }, 1_500, 'ainda restam R$ 485,00', null],
])('limite de hoje %s', async (_name, over, daily_used_cents, left, reason) => {
  server.use(http.get('*/v1/me', () => HttpResponse.json({ ...me, ...over, daily_used_cents })))
  open('/')
  const card = await screen.findByText(/Limite de hoje/)
  expect(text(card)).toContain(`Limite de hoje para outras pessoas: ${left}`)
  if (reason) expect(text(card.parentElement!)).toMatch(reason)
  else expect(text(screen.getByRole('main'))).not.toMatch(/o teto é/)
})

it('pede as 5 últimas e diz com quem foi cada uma, quando e com o sinal de quem vê', async () => {
  let limit: string | null = null
  server.use(
    http.get('*/v1/transactions', ({ request }) => {
      limit = new URL(request.url).searchParams.get('limit')
      return HttpResponse.json({
        items: [
          item(1, 'transfer', own('Principal'), other('Caio Fictício')),
          item(2, 'transfer', other('Bia Fictícia'), own('Principal')),
          item(3, 'deposit', provider, own('Principal')),
          item(4, 'reversal', other('Caio Fictício'), own('Principal')),
          item(5, 'reversal', own('Principal'), other('Bia Fictícia')),
        ],
        next_cursor: null,
      })
    }),
  )
  open('/')
  const all = await rows()
  expect(limit).toBe('5')
  const when = '20/12/2026, 14:20'
  expect(all.map(text)).toEqual([
    `Transferência para Caio Fictício${when}- R$ 10,00`,
    `Transferência de Bia Fictícia${when}+ R$ 20,00`,
    `Depósito · Provedor de pagamentos${when}+ R$ 30,00`,
    `Estorno de Caio Fictício${when}+ R$ 40,00`,
    `Estorno para Bia Fictícia${when}- R$ 50,00`,
  ])
  expect(within(all[0]!).getByRole('link').getAttribute('href')).toBe('/transacoes/019b5170-0a00-7000-8000-000000000101')
})

it('recusada e entre carteiras próprias não levam sinal de dinheiro que entrou ou saiu', async () => {
  list([
    item(1, 'transfer', own('Principal'), other('Caio Fictício'), { status: 'rejected', rejection_code: 'insufficient_funds' }),
    item(2, 'transfer', own('Principal'), own('Viagem')),
  ])
  open('/')
  const [rejected, between] = await rows()
  expect(text(rejected!)).toBe('Transferência para Caio Fictício20/12/2026, 14:20R$ 10,00Recusada')
  expect(text(between!)).toBe('De Principal para Viagem20/12/2026, 14:20R$ 20,00Entre suas carteiras')
})

it('lista que falha não esconde o saldo', async () => {
  server.use(problem('get', '/transactions', 503, 'temporarily_unavailable'))
  open('/')
  expect((await screen.findByRole('alert')).textContent).toContain('Mensagem de temporarily_unavailable.')
  await screen.findByText('R$ 1.234,56')
})

it('sem carteira convida a criar uma, sem atalhos que não levam a nada', async () => {
  server.use(http.get('*/v1/wallets', () => HttpResponse.json({ items: [] })))
  open('/')
  const link = await screen.findByRole('link', { name: 'Criar carteira' })
  expect(link.getAttribute('href')).toBe('/carteiras')
  expect(within(screen.getByRole('main')).queryByRole('link', { name: 'Transferir' })).toBeNull()
})

it('sem movimento diz isso', async () => {
  list([])
  open('/')
  await screen.findByText('Nenhum movimento ainda.')
})

it.each(['/dashboard', '/wallets'])('falha em %s mostra a mensagem', async (path) => {
  server.use(problem('get', path, 503, 'temporarily_unavailable'))
  open('/')
  expect((await screen.findByRole('alert')).textContent).toContain('Mensagem de temporarily_unavailable.')
})
