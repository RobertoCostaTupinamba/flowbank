import { screen } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { listPending } from '../../pending/store'
import type { components } from '../../schema'
import { click, open, server, type, wait } from '../../test/app'
import { me } from '../auth/mocks'
import { wallet } from '../wallets/mocks'

beforeAll(() => server.listen({ onUnhandledFrame: 'error' }))
afterAll(() => server.close())
beforeEach(() => {
  localStorage.clear()
  vi.useFakeTimers()
})
afterEach(() => {
  server.resetHandlers()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

const id = '019b5170-0a00-7000-8000-000000000001'
const deposit: components['schemas']['Deposit'] = {
  id,
  wallet_id: wallet.id,
  amount_cents: 5000,
  status: 'requested',
  payment_url: null,
  transaction_id: null,
  created_at: '2026-12-20T12:00:00Z',
}
const url = 'http://pagamento.localhost:18090/pay/ficticio'
const heading = (name: string) => screen.getByRole('heading', { level: 1, name })
const problem = (status: number, code: string, title: string) =>
  HttpResponse.json({ status, code, title }, { status })

function serve(reply: () => Response = () => HttpResponse.json(deposit, { status: 202 })) {
  const posts: { key: string | null; body: unknown }[] = []
  server.use(
    http.post('*/v1/deposits', async ({ request }) => {
      posts.push({ key: request.headers.get('Idempotency-Key'), body: await request.json() })
      return reply()
    }),
  )
  return posts
}
async function ask(amount: string) {
  open('/depositos/novo')
  await wait(10)
  type('Valor', amount)
  await click('Continuar')
}

describe('novo depósito', () => {
  it('sem carteira, convida a criar uma', async () => {
    server.use(http.get('*/v1/wallets', () => HttpResponse.json({ items: [] })))
    open('/depositos/novo')
    await wait(10)
    expect(screen.getByRole('link', { name: 'Criar carteira' }).getAttribute('href')).toBe('/carteiras')
  })

  it('pergunta o valor, confirma e envia com chave', async () => {
    const posts = serve()
    await ask('4,35')
    expect(heading('Confirme o depósito')).toBeTruthy()
    expect(posts).toEqual([])
    await click('Pedir depósito')
    await wait(10)
    expect(posts).toEqual([{ key: expect.stringMatching(/^[0-9a-f-]{36}$/), body: { wallet_id: wallet.id, amount_cents: 435 } }])
    expect(heading('Pedido de depósito recebido')).toBeTruthy()
    expect(screen.getByRole('link', { name: 'Acompanhar o depósito' }).getAttribute('href')).toBe(`/depositos/${id}`)
    expect(listPending(me.id)).toEqual([])
  })

  it('acima de R$ 10.000,00 não passa', async () => {
    await ask('10.000,01')
    expect(screen.getByRole('alert').textContent).toContain('10.000,00')
    expect(heading('Quanto você quer depositar?')).toBeTruthy()
  })

  it.each([
    [422, 'daily_deposit_limit_exceeded', 'Passa do limite de depósitos do dia.'],
    [422, 'wallet_frozen', 'Carteira bloqueada.'],
    [404, 'not_found', 'Carteira não encontrada.'],
  ])('%i %s mostra a mensagem e encerra', async (status, code, title) => {
    serve(() => problem(status, code, title))
    await ask('1,00')
    await click('Pedir depósito')
    await wait(10)
    expect(heading('Depósito recusado')).toBeTruthy()
    expect(screen.getByRole('alert').textContent).toContain(title)
    expect(screen.queryAllByText('O limite se renova à meia-noite, no horário de Brasília.')).toHaveLength(code.includes('limit') ? 1 : 0)
    // O que resta na tela inicial é o de transferências.
    expect(screen.queryByText(/ainda restam/)).toBeNull()
    expect(listPending(me.id)).toEqual([])
  })

  it('503 repete com a mesma chave e mantém a pendência', async () => {
    const posts = serve(() => problem(503, 'temporarily_unavailable', 'Indisponível.'))
    await ask('1,15')
    await click('Pedir depósito')
    await wait(8_000)
    expect(posts).toHaveLength(4)
    expect(new Set(posts.map((p) => p.key)).size).toBe(1)
    expect(heading('Não sabemos se a operação foi concluída')).toBeTruthy()
    expect(listPending(me.id)).toHaveLength(1)
  })
})

it('quando a pessoa muda, o formulário sai da tela e a página recarrega', async () => {
  const reload = vi.fn()
  vi.stubGlobal('location', { ...window.location, origin: window.location.origin, reload })
  await ask('4,35')
  expect(heading('Confirme o depósito')).toBeTruthy()
  server.use(http.get('*/v1/me', () => HttpResponse.json({ ...me, id: '019b5170-0a00-7000-8000-0000000000ff' })))
  await wait(15_000)
  expect(reload).toHaveBeenCalledOnce()
  expect(document.body.textContent).toBe('')
})

describe('situação do depósito', () => {
  function watch(next: () => components['schemas']['Deposit']) {
    let calls = 0
    server.use(
      http.get('*/v1/deposits/:id', () => {
        calls++
        return HttpResponse.json(next())
      }),
    )
    return () => calls
  }

  it('consulta a cada 2 s até ter endereço e a cada 5 s depois', async () => {
    let current = deposit
    const calls = watch(() => current)
    open(`/depositos/${id}`)
    await wait(10)
    expect(screen.queryByRole('link', { name: /Pagar/ })).toBeNull()
    await wait(2_000)
    expect(calls()).toBe(2)
    current = { ...deposit, status: 'awaiting_payment', payment_url: url }
    await wait(2_000)
    expect(calls()).toBe(3)
    const pay = screen.getByRole('link', { name: /Pagar/ })
    expect([pay.getAttribute('href'), pay.getAttribute('target')]).toEqual([url, '_blank'])
    expect(pay.getAttribute('rel')).toContain('noopener')
    expect(pay.className).toContain('bg-brand')
    await wait(4_900)
    expect(calls()).toBe(3)
    await wait(200)
    expect(calls()).toBe(4)
  })

  it('creditado para de consultar e leva à transação', async () => {
    const calls = watch(() => ({ ...deposit, status: 'credited', transaction_id: id }))
    open(`/depositos/${id}`)
    await wait(10)
    expect(screen.getByRole('link', { name: 'Ver transação' })).toBeTruthy()
    await wait(60_000)
    expect(calls()).toBeLessThanOrEqual(2) // a invalidação do crédito pode consultar mais uma vez
  })

  it('endereço que não é http não vira link', async () => {
    watch(() => ({ ...deposit, status: 'awaiting_payment', payment_url: 'javascript:alert(1)' }))
    open(`/depositos/${id}`)
    await wait(10)
    expect(screen.queryByRole('link', { name: /Pagar/ })).toBeNull()
  })

  it('a lista mostra situação e valor', async () => {
    open('/depositos')
    await wait(10)
    expect(screen.getByRole('link', { name: /Aguardando pagamento/ }).getAttribute('href')).toBe(`/depositos/${id}`)
    expect(screen.getByRole('link', { name: 'Novo depósito' })).toBeTruthy()
  })
})
