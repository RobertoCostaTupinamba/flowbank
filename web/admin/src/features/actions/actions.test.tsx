import { QueryClientProvider } from '@tanstack/react-query'
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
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
// Os demais pedidos, menos o /me: decisões e consultas de cliente.
const calls: string[] = []
beforeAll(() => {
  server.listen({ onUnhandledFrame: 'error' })
  server.events.on('request:start', ({ request }) => {
    const url = new URL(request.url)
    if (request.method === 'GET' && url.pathname === '/v1/actions') lists.push(url.search)
    else if (url.pathname !== '/v1/me') calls.push(`${request.method} ${url.pathname}${url.search}`)
  })
})
afterEach(() => {
  server.resetHandlers()
  lists.length = 0
  calls.length = 0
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

const buttons = (element: Element) =>
  within(element as HTMLElement)
    .queryAllByRole('button')
    .map((button) => button.textContent)

const problem = (status: number, code: string, title: string) => HttpResponse.json({ title, status, code }, { status })

const decide = (verb: 'confirm' | 'deny', reply: () => Response | Promise<Response>) =>
  server.use(http.post(`*/v1/actions/:actionId/${verb}`, reply))

// Abre o diálogo pelo botão da linha; o que volta é o diálogo aberto.
async function ask(app: ReturnType<typeof open>, n: number, name: string) {
  await app.user.click(await within(await row(n)).findByRole('button', { name }))
  return screen.getByRole('dialog')
}
const press = (app: ReturnType<typeof open>, dialog: HTMLElement, name: string) =>
  app.user.click(within(dialog).getByRole('button', { name }))
const disabled = (dialog: HTMLElement, name: string) => within(dialog).getByRole<HTMLButtonElement>('button', { name }).disabled

describe('quem pode decidir', () => {
  it('pedido de outro confirma ou recusa; o próprio só desiste; decidido, ninguém', async () => {
    answer(() => page([item(1), item(2, { requested_by: ME }), item(3, { status: 'applied', requested_by: ME })]))
    open()
    const other = await row(1)
    await within(other).findByRole('button', { name: 'Confirmar' })
    expect(buttons(other)).toEqual(['Ver cliente', 'Confirmar', 'Recusar'])
    expect(within(other).getByText('Outro administrador')).toBeTruthy()
    const own = await row(2)
    expect(buttons(own)).toEqual(['Ver cliente', 'Desistir'])
    expect(within(own).getByText('Você')).toBeTruthy()
    expect(within(own).getByText('Outro administrador precisa confirmar.')).toBeTruthy()
    const done = await row(3)
    expect(buttons(done)).toEqual(['Ver cliente'])
    expect(within(done).getByText('Você')).toBeTruthy()
    expect(done.textContent).not.toContain('precisa confirmar')
  })

  it('sem o /me, não diz por quem nem oferece decisão, e mostra o erro', async () => {
    answer(() => page([item(1), item(2, { requested_by: ME })]))
    // O primeiro /me é o do portão; o segundo, o da fila.
    server.use(http.get('*/v1/me', () => problem(503, 'temporarily_unavailable', 'Sem o /me.')))
    server.use(http.get('*/v1/me', () => HttpResponse.json({ id: ME, email: 'a@exemplo.test', display_name: 'A' }), { once: true }))
    open()
    expect((await screen.findByRole('alert')).textContent).toContain('Sem o /me.')
    for (const n of [1, 2]) {
      const line = await row(n)
      expect(buttons(line)).toEqual(['Ver cliente'])
      expect(line.textContent).not.toMatch(/Você|administrador/)
    }
  })

  it('um 401 passageiro no /me é conferido de novo, e os botões aparecem', async () => {
    answer(() => page([item(1)]))
    // O primeiro /me é o do portão; o segundo, o da fila.
    let asked = 0
    server.use(http.get('*/v1/me', () => (++asked === 2 ? problem(401, 'unauthenticated', 'Passageiro.') : undefined)))
    open()
    expect(await within(await row(1)).findByRole('button', { name: 'Confirmar' })).toBeTruthy()
    expect(screen.queryByRole('alert')).toBeNull()
    expect(asked).toBe(3)
  })
})

describe('decidir', () => {
  it('mostra o que vai acontecer antes de enviar; Voltar não envia nada', async () => {
    answer(() => page([item(1)]))
    const app = open()
    const dialog = await ask(app, 1, 'Confirmar')
    for (const shown of ['Desbloqueio de carteira', uuid(201), 'Motivo 1.', 'A carteira volta a enviar dinheiro na hora.'])
      expect(dialog.textContent).toContain(shown)
    await press(app, dialog, 'Voltar')
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(calls).toEqual([])
  })

  it.each([
    ['Confirmar', 'raise_limit', OTHER, 'confirm', 'O pedido passa a valer na hora.'],
    ['Confirmar', 'unfreeze_wallet', OTHER, 'confirm', 'A carteira volta a enviar dinheiro na hora.'],
    ['Recusar', 'unfreeze_wallet', OTHER, 'deny', 'O pedido é encerrado sem ser aplicado. A carteira continua bloqueada.'],
    ['Recusar', 'raise_limit', OTHER, 'deny', 'O pedido é encerrado sem ser aplicado.'],
    ['Desistir', 'unfreeze_wallet', ME, 'deny', 'O pedido é encerrado sem ser aplicado. A carteira continua bloqueada.'],
  ] as const)('%s (%s): envia uma vez, fecha e refaz a lista', async (name, kind, requested_by, verb, consequence) => {
    answer(() => page([item(1, { kind, requested_by })]))
    const app = open()
    const dialog = await ask(app, 1, name)
    expect(within(dialog).getByText(consequence)).toBeTruthy()
    answer(() => page([]))
    await press(app, dialog, name)
    expect(await screen.findByRole('heading', { name: 'Nenhum pedido aguardando.' })).toBeTruthy()
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(calls).toEqual([`POST /v1/actions/${uuid(101)}/${verb}`])
    expect(lists).toHaveLength(2)
  })

  it('enquanto envia, nem o envio nem o Voltar nem o Esc funcionam', async () => {
    answer(() => page([item(1)]))
    let release = () => {}
    decide('confirm', async () => {
      await new Promise<void>((resolve) => (release = resolve))
      return HttpResponse.json(item(1, { status: 'applied' }))
    })
    const app = open()
    const dialog = await ask(app, 1, 'Confirmar')
    await press(app, dialog, 'Confirmar')
    await waitFor(() => expect(calls).toHaveLength(1))
    expect([disabled(dialog, 'Confirmar'), disabled(dialog, 'Voltar')]).toEqual([true, true])
    fireEvent(dialog, new Event('cancel', { cancelable: true }))
    expect(screen.getByRole('dialog')).toBe(dialog)
    await act(async () => release())
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  })

  it('409: a lista se refaz, a linha sai e o diálogo fica com a mensagem', async () => {
    answer(() => page([item(1)]))
    decide('confirm', () => problem(409, 'already_decided', 'Este pedido já foi decidido, cancelado ou venceu.'))
    const app = open()
    const dialog = await ask(app, 1, 'Confirmar')
    answer(() => page([]))
    await press(app, dialog, 'Confirmar')
    expect(await screen.findByRole('heading', { name: 'Nenhum pedido aguardando.' })).toBeTruthy()
    expect(screen.getByRole('dialog')).toBe(dialog)
    expect(within(dialog).getByRole('alert').textContent).toContain('Este pedido já foi decidido, cancelado ou venceu.')
    expect(dialog.textContent).toContain('Motivo 1.')
    expect(calls).toHaveLength(1)
  })

  it('"Carregar mais" logo depois de decidir não cancela o refazer da lista', async () => {
    answer(() => page([item(1)], 'mais'))
    const app = open()
    const dialog = await ask(app, 1, 'Confirmar')
    let release = () => {}
    server.use(
      http.get('*/v1/actions', async ({ request }) => {
        if (new URL(request.url).searchParams.get('cursor')) return page([item(2)])
        await new Promise<void>((resolve) => (release = resolve))
        return page([])
      }),
    )
    await press(app, dialog, 'Confirmar')
    await waitFor(() => expect(lists).toHaveLength(2))
    await app.user.click(screen.getByRole('button', { name: /^Carrega/ }))
    await act(async () => release())
    expect(await screen.findByRole('heading', { name: 'Nenhum pedido aguardando.' })).toBeTruthy()
  })

  it('outra recusa fica no diálogo, sem repetir o envio, e não passa para o próximo', async () => {
    answer(() => page([item(1), item(2)]))
    decide('confirm', () => problem(403, 'second_person_required', 'Outro administrador precisa confirmar este pedido.'))
    const app = open()
    const dialog = await ask(app, 1, 'Confirmar')
    await press(app, dialog, 'Confirmar')
    expect((await within(dialog).findByRole('alert')).textContent).toContain('Outro administrador precisa confirmar este pedido.')
    expect(calls).toHaveLength(1)
    expect(lists).toHaveLength(1)
    await press(app, dialog, 'Voltar')
    expect(within(await ask(app, 2, 'Recusar')).queryByRole('alert')).toBeNull()
  })
})

// Segura a resposta da busca de cliente até a função devolvida ser chamada.
function slowLookup() {
  let release = () => {}
  server.use(
    http.get('*/v1/customers', async () => {
      await new Promise<void>((resolve) => (release = resolve))
      return HttpResponse.json({
        items: [{ id: uuid(1), email: 'a@exemplo.test', display_name: 'A', created_at: '2026-12-20T12:00:00Z' }],
      })
    }),
  )
  return () => release()
}

it('confirmar sem código recente pede o código; cancelar volta ao pedido, sem erro e sem repetir', async () => {
  answer(() => page([item(1)]))
  decide('confirm', () => problem(403, 'step_up_required', 'Confirme sua identidade.'))
  const app = open()
  const dialog = await ask(app, 1, 'Confirmar')
  await press(app, dialog, 'Confirmar')
  const code = await screen.findByRole('dialog', { name: 'Confirme sua identidade' })
  await press(app, code, 'Cancelar')
  expect(screen.queryByRole('dialog', { name: 'Confirme sua identidade' })).toBeNull()
  expect(screen.getByRole('dialog', { name: 'Confirmar pedido' })).toBe(dialog)
  expect(within(dialog).queryByRole('alert')).toBeNull()
  expect(disabled(dialog, 'Confirmar')).toBe(false)
  expect(calls).toEqual([`POST /v1/actions/${uuid(101)}/confirm`])
})

describe('Ver cliente', () => {
  const lookup = `GET /v1/customers?q=${uuid(201)}`

  it('consulta só no clique e abre a ficha do dono', async () => {
    answer(() => page([item(1), item(2, { wallet_id: null })]))
    const app = open()
    const line = await row(1)
    expect(buttons(await row(2))).not.toContain('Ver cliente')
    expect(calls).toEqual([])
    await app.user.click(within(line).getByRole('button', { name: 'Ver cliente' }))
    await screen.findByRole('heading', { level: 1, name: 'Cliente' })
    expect(app.router.state.location.pathname).toBe(`/clientes/${uuid(1)}`)
    expect(calls[0]).toBe(lookup)
    expect(calls.filter((call) => call === lookup)).toHaveLength(1)
  })

  it('sem dono, avisa na linha', async () => {
    answer(() => page([item(1)]))
    server.use(http.get('*/v1/customers', () => HttpResponse.json({ items: [] })))
    const app = open()
    const line = await row(1)
    await app.user.click(within(line).getByRole('button', { name: 'Ver cliente' }))
    expect(await within(line).findByText('Não encontramos o dono desta carteira.')).toBeTruthy()
    expect(app.router.state.location.pathname).toBe('/atos')
  })

  it('a falha aparece na linha', async () => {
    answer(() => page([item(1)]))
    server.use(http.get('*/v1/customers', () => problem(429, 'rate_limited', 'Muitas consultas.')))
    const app = open()
    const line = await row(1)
    await app.user.click(within(line).getByRole('button', { name: 'Ver cliente' }))
    expect((await within(line).findByRole('alert')).textContent).toContain('Muitas consultas.')
    expect(calls).toEqual([lookup])
  })

  it('quem saiu da fila antes da resposta não é levado à ficha', async () => {
    answer(() => page([item(1)]))
    const release = slowLookup()
    const app = open()
    await app.user.click(within(await row(1)).getByRole('button', { name: 'Ver cliente' }))
    await waitFor(() => expect(calls).toHaveLength(1))
    await act(() => app.router.navigate('/alertas'))
    await act(async () => release())
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)))
    expect(app.router.state.location.pathname).toBe('/alertas')
  })

  it('a resposta que chega no meio de uma decisão espera o diálogo fechar', async () => {
    answer(() => page([item(1), item(2)]))
    const release = slowLookup()
    const app = open()
    await app.user.click(within(await row(1)).getByRole('button', { name: 'Ver cliente' }))
    const dialog = await ask(app, 2, 'Confirmar')
    await act(async () => release())
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)))
    expect(app.router.state.location.pathname).toBe('/atos')
    expect(screen.getByRole('dialog')).toBe(dialog)
    await press(app, dialog, 'Voltar')
    await screen.findByRole('heading', { level: 1, name: 'Cliente' })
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
