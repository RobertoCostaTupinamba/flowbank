import { QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { http, HttpResponse } from 'msw'
import { setupServer } from 'msw/node'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import { api } from '../../api'
import { handlers } from '../../mocks/handlers'
import { createQueryClient } from '../../queryClient'
import { routes } from '../../routes'
import type { components } from '../../schema'

type S = components['schemas']

const server = setupServer(...handlers)
// A consulta de cada pedido à fila, na ordem.
const lists: string[] = []
beforeAll(() => {
  server.listen({ onUnhandledFrame: 'error' })
  server.events.on('request:start', ({ request }) => {
    const url = new URL(request.url)
    if (request.method === 'GET' && url.pathname === '/v1/actions') lists.push(url.search)
  })
})
afterEach(() => {
  server.resetHandlers()
  lists.length = 0
  vi.useRealTimers()
})
afterAll(() => server.close())

const uuid = (n: number) => `019b5170-0a00-7000-8000-${String(n).padStart(12, '0')}`
const ME = uuid(1)
const OTHER = uuid(2)

const item = (n: number, over: Partial<S['AdminAction']> = {}): S['AdminAction'] => ({
  id: uuid(100 + n),
  kind: 'unfreeze_wallet',
  user_id: null,
  wallet_id: uuid(200 + n),
  deposit_id: null,
  new_limit_cents: null,
  reason: `Motivo ${n}.`,
  status: 'pending',
  requested_by: OTHER,
  requested_at: '2026-12-22T15:30:00Z',
  decided_by: null,
  decided_at: null,
  ...over,
})

const page = (items: S['AdminAction'][], next_cursor: string | null = null) => HttpResponse.json({ items, next_cursor })
const answer = (reply: (query: URLSearchParams) => HttpResponse<never> | ReturnType<typeof page>) =>
  server.use(http.get('*/v1/actions', ({ request }) => reply(new URL(request.url).searchParams)))

function open() {
  const router = createMemoryRouter(routes, { initialEntries: ['/atos'] })
  render(
    <QueryClientProvider client={createQueryClient()}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return { router, user: userEvent.setup() }
}

// A linha do pedido, achada pelo motivo.
const row = async (n: number) => (await screen.findByText(`Motivo ${n}.`)).closest('li')!
const textOf = (element: Element) => element.textContent!.replace(/\s/g, ' ')
const everyone = () => screen.getByRole('button', { name: 'Todos' })

describe('fila de atos', () => {
  it('abre em Aguardando, com o que cada pedido é', async () => {
    answer(() => page([item(1)]))
    open()
    const first = await row(1)
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Atos')
    expect(document.title).toBe('Atos · Administração FlowBank')
    for (const shown of ['Desbloqueio de carteira', uuid(201), 'Motivo 1.', '22/12/2026, 12:30', 'Aguardando'])
      expect(textOf(first)).toContain(shown)
    expect(everyone().getAttribute('aria-pressed')).toBe('false')
    expect(lists).toEqual(['?status=pending'])
  })

  it('Todos tira o filtro, carrega mais pelo cursor e mostra as seis situações', async () => {
    answer((query) => {
      if (query.get('status')) return page([item(1)])
      if (query.get('cursor'))
        return page([
          item(5, { status: 'expired', kind: 'reset_second_factor', wallet_id: null }),
          item(6, { status: 'denied', decided_by: OTHER, kind: 'close_deposit', wallet_id: null }),
          item(7, { status: 'denied', decided_by: ME, kind: 'revoke_sessions', wallet_id: null }),
        ])
      return page(
        [
          item(1),
          item(2, { status: 'applied', kind: 'freeze_wallet' }),
          item(3, { status: 'denied', decided_by: ME, kind: 'lower_limit', wallet_id: null }),
          item(4, { status: 'cancelled', kind: 'raise_limit', wallet_id: null }),
        ],
        'mais',
      )
    })
    const { user } = open()
    await row(1)
    await user.click(everyone())
    expect(everyone().getAttribute('aria-pressed')).toBe('true')
    await row(2)
    await user.click(screen.getByRole('button', { name: 'Carregar mais' }))
    await row(7)
    expect(lists).toEqual(['?status=pending', '', '?cursor=mais'])
    expect(screen.queryByRole('button', { name: 'Carregar mais' })).toBeNull()

    for (const [n, kind, status] of [
      [1, 'Desbloqueio de carteira', 'Aguardando'],
      [2, 'Bloqueio de carteira', 'Aplicado'],
      [3, 'Redução de limite', 'Recusado'],
      [4, 'Aumento de limite', 'Cancelado'],
      [5, 'Redefinição do segundo fator', 'Vencido'],
      [6, 'Encerramento de depósito', 'Desistência'],
      [7, 'Encerramento de sessões', 'Recusado'],
    ] as const) {
      const shown = within(await row(n))
      expect(shown.getByText(kind)).toBeTruthy()
      expect(shown.getByText(status)).toBeTruthy()
    }
  })

  it('vazio, em Aguardando e em Todos', async () => {
    answer(() => page([]))
    const { user } = open()
    expect(await screen.findByRole('heading', { name: 'Nenhum pedido aguardando.' })).toBeTruthy()
    await user.click(everyone())
    expect(await screen.findByRole('heading', { name: 'Nenhum pedido ainda.' })).toBeTruthy()
  })

  it('a falha da lista aparece na tela', async () => {
    answer(() => HttpResponse.json({ title: 'Caiu.', status: 503, code: 'temporarily_unavailable' }, { status: 503 }) as never)
    open()
    expect((await screen.findByRole('alert')).textContent).toContain('Caiu.')
    expect(screen.queryByRole('status', { name: 'Carregando' })).toBeNull()
  })

  it('dez minutos com a tela aberta: nenhum pedido novo', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    answer(() => page([item(1)]))
    open()
    await row(1)
    await act(() => vi.advanceTimersByTimeAsync(10 * 60_000))
    expect(lists).toHaveLength(1)
  })

  it('voltar à aba refaz a lista', async () => {
    answer(() => page([item(1)]))
    open()
    await row(1)
    answer(() => page([item(2)]))
    await act(async () => void document.dispatchEvent(new Event('visibilitychange', { bubbles: true })))
    await row(2)
    await waitFor(() => expect(lists).toHaveLength(2))
  })
})

it('o MSW da fila filtra pela situação e só aplica o bloqueio na hora', async () => {
  const listed = async (status?: S['AdminAction']['status']) => (await api.GET('/actions', { params: { query: { status } } })).data!.items
  expect(await listed('applied')).toEqual([])
  expect(await listed('pending')).toHaveLength(1)
  expect(await listed()).toHaveLength(1)
  const created = async (kind: S['ActionKind']) =>
    (await api.POST('/actions', { body: { kind, wallet_id: uuid(1), reason: 'Conta invadida.' } })).data!
  expect(await created('freeze_wallet')).toMatchObject({ kind: 'freeze_wallet', status: 'applied', decided_by: null })
  expect(await created('unfreeze_wallet')).toMatchObject({ kind: 'unfreeze_wallet', status: 'pending', decided_by: null })
})
