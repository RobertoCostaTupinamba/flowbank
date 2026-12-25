import { screen, within } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { expect, it } from 'vitest'
import { open, problem, setup } from '../auth/testing'

const server = setup()
const text = (node: HTMLElement) => node.textContent!.replace(/\u00a0/g, ' ')

it('mostra saudação, saldo, atalhos, limite e os dias com movimento, do mais novo para o mais antigo', async () => {
  open('/')
  await screen.findByText('R$ 1.234,56')
  const main = screen.getByRole('main')
  expect(text(main)).toContain('Olá, Ana Fictícia')
  expect(text(main)).toContain('Limite de hoje: ainda restam R$ 4.985,00')
  expect(screen.getByRole('link', { name: 'Extrato' }).getAttribute('href')).toBe(
    '/carteiras/019b5170-0a00-7000-8000-000000000001/extrato',
  )
  const rows = within(await screen.findByRole('list', { name: 'Últimos movimentos' })).getAllByRole('listitem')
  expect(rows.map((row) => text(row).replace(/^\d\d\/\d\d\/\d{4}/, ''))).toEqual(['+ R$ 50,00', '- R$ 15,00'])
})

it('sem carteira convida a criar uma, sem atalhos que não levam a nada', async () => {
  server.use(http.get('*/v1/wallets', () => HttpResponse.json({ items: [] })))
  open('/')
  const link = await screen.findByRole('link', { name: 'Criar carteira' })
  expect(link.getAttribute('href')).toBe('/carteiras')
  expect(within(screen.getByRole('main')).queryByRole('link', { name: 'Transferir' })).toBeNull()
})

it('sem movimento diz isso', async () => {
  server.use(http.get('*/v1/dashboard', () => HttpResponse.json({ total_balance_cents: 0, in_cents: 0, out_cents: 0, days: [] })))
  open('/')
  await screen.findByText('Nenhum movimento nos últimos 30 dias.')
})

it.each(['/dashboard', '/wallets'])('falha em %s mostra a mensagem', async (path) => {
  server.use(problem('get', path, 503, 'temporarily_unavailable'))
  open('/')
  expect((await screen.findByRole('alert')).textContent).toContain('Mensagem de temporarily_unavailable.')
})
