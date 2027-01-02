import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { http, HttpResponse } from 'msw'
import { setupServer } from 'msw/node'
import { StrictMode } from 'react'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import { handlers } from '../../mocks/handlers'
import { routes } from '../../routes'
import type { components } from '../../schema'

type S = components['schemas']

const server = setupServer(...handlers)
// Só as consultas de cliente: são as que o servidor conta e audita.
const requests: string[] = []
beforeAll(() => {
  server.listen({ onUnhandledFrame: 'error' })
  server.events.on('request:start', ({ request }) => {
    const url = new URL(request.url)
    if (url.pathname.startsWith('/v1/customers')) requests.push(url.pathname + url.search)
  })
})
afterEach(() => {
  server.resetHandlers()
  requests.length = 0
  vi.useRealTimers()
})
afterAll(() => server.close())

const id = '019b5170-0a00-7000-8000-000000000001'
const NOT_FOUND_TITLE = 'Nenhum cliente com esse e-mail ou id.'
const FIELD = 'E-mail, id da pessoa ou id da carteira'

const detail: S['CustomerDetail'] = {
  customer: { id, email: 'ana@exemplo.test', display_name: 'Ana Fictícia', created_at: '2026-12-20T12:00:00Z' },
  second_factor_enabled: true,
  daily_limit_cents: 500000,
  daily_used_cents: 1500,
  wallets: [
    { id: '019b5170-0a00-7000-8000-00000000000a', name: 'Viagem', balance_cents: 123456, frozen_at: null },
    { id: '019b5170-0a00-7000-8000-00000000000b', name: 'Casa', balance_cents: 50, frozen_at: '2026-12-22T15:30:00Z' },
  ],
}

const answer = (body: S['CustomerDetail']) => server.use(http.get('*/v1/customers/:userId', () => HttpResponse.json(body)))

const problem = (path: string, status: number, code: string, extra: { fields?: Record<string, string>; retryAfter?: number } = {}) =>
  server.use(
    http.get(`*/v1${path}`, () =>
      HttpResponse.json(
        { title: `Mensagem de ${code}.`, status, code, fields: extra.fields },
        { status, headers: extra.retryAfter ? { 'Retry-After': String(extra.retryAfter) } : {} },
      ),
    ),
  )

const h1 = (name: string) => screen.findByRole('heading', { level: 1, name })
// O texto que a tela mostra, sem os espaços não separáveis do Intl.
const text = () => screen.getByRole('main').textContent!.replace(/\s/g, ' ')

function open(path: string | { pathname: string; state: unknown }, { strict = false } = {}) {
  // Sem os padrões do admin: as opções que seguram os pedidos e o cache têm de estar na própria tela.
  const client = new QueryClient()
  const router = createMemoryRouter(routes, { initialEntries: [path] })
  const app = (
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  render(strict ? <StrictMode>{app}</StrictMode> : app)
  return { client, router, user: userEvent.setup() }
}

async function search(app: ReturnType<typeof open>, q: string) {
  const field = await screen.findByLabelText(FIELD)
  await app.user.clear(field)
  await app.user.type(field, q)
  await app.user.click(screen.getByRole('button', { name: 'Buscar' }))
}

async function page() {
  const app = open(`/clientes/${id}`)
  await screen.findByText('ana@exemplo.test')
  return app
}

const follows = (a: Element, b: Element) => !!(a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING)
const update = () => screen.getByRole('button', { name: 'Atualizar' })
const address = (app: ReturnType<typeof open>) => {
  const { pathname, search, hash, state } = app.router.state.location
  return { pathname, search, hash, state }
}
const untouched = { pathname: '/clientes', search: '', hash: '', state: null }

describe('busca de cliente', () => {
  it('manda o texto como foi digitado, uma vez por envio, e a linha abre a página', async () => {
    const app = open('/clientes')
    await search(app, 'Ana@Exemplo.test')
    const row = await screen.findByRole('link', { name: /Ana Fictícia/ })
    expect(row.textContent).toContain('ana@exemplo.test')
    expect(requests).toEqual(['/v1/customers?q=Ana%40Exemplo.test'])
    expect(address(app)).toEqual(untouched)

    await app.user.click(screen.getByRole('button', { name: 'Buscar' }))
    await screen.findByRole('link', { name: /Ana Fictícia/ })
    expect(requests).toHaveLength(2)
    // Nada do que foi buscado fica em cache.
    expect(app.client.getQueryCache().getAll()).toEqual([])
    expect(app.client.getMutationCache().getAll()).toEqual([])

    await app.user.click(screen.getByRole('link', { name: /Ana Fictícia/ }))
    await h1('Cliente')
    expect(app.router.state.location.pathname).toBe(`/clientes/${id}`)
    expect(app.router.state.location.search).toBe('')
  })

  it('o navegador não guarda o que foi digitado', async () => {
    open('/clientes')
    expect((await screen.findByLabelText(FIELD)).getAttribute('autocomplete')).toBe('off')
  })

  it('sem resultado, diz que a busca é exata', async () => {
    server.use(http.get('*/v1/customers', () => HttpResponse.json({ items: [] })))
    const app = open('/clientes')
    await search(app, 'ninguem@exemplo.test')
    expect(await screen.findByRole('heading', { name: NOT_FOUND_TITLE })).toBeTruthy()
    expect(screen.getByText('A busca só encontra o texto exato.')).toBeTruthy()
    expect(address(app)).toEqual(untouched)
  })

  it('422: a mensagem do servidor fica no campo', async () => {
    problem('/customers', 422, 'validation_failed', { fields: { q: 'Digite um e-mail ou um id.' } })
    const app = open('/clientes')
    await search(app, 'x')
    expect((await screen.findByRole('alert')).textContent).toBe('Digite um e-mail ou um id.')
    expect(screen.getByLabelText(FIELD).getAttribute('aria-invalid')).toBe('true')
    expect(screen.queryByRole('heading', { name: NOT_FOUND_TITLE })).toBeNull()
    expect(address(app)).toEqual(untouched)
  })

  it('429: mostra a mensagem do servidor e não tenta de novo', async () => {
    problem('/customers', 429, 'rate_limited', { retryAfter: 30 })
    const app = open('/clientes')
    await search(app, 'ana@exemplo.test')
    const alert = await screen.findByRole('alert')
    expect(alert.textContent).toContain('Mensagem de rate_limited.')
    expect(alert.textContent).toContain('Espere 30 s')
    expect(requests).toHaveLength(1)
    expect(address(app)).toEqual(untouched)
  })
})

describe('página do cliente', () => {
  it('mostra a pessoa, os limites e as carteiras na ordem recebida', async () => {
    answer(detail)
    await page()
    expect(await h1('Cliente')).toBeTruthy()
    expect(screen.getByRole('heading', { level: 2, name: 'Ana Fictícia' })).toBeTruthy()
    for (const shown of [`Id${id}`, 'Cliente desde20/12/2026', 'Segundo fatorLigado', 'Limite diárioR$ 5.000,00', 'Usado hojeR$ 15,00'])
      expect(text()).toContain(shown)
    const [first, second] = within(screen.getByRole('list', { name: 'Carteiras' })).getAllByRole('listitem')
    expect(first!.textContent).toContain('Viagem')
    expect(first!.textContent).toContain('019b5170-0a00-7000-8000-00000000000a')
    expect(first!.textContent!.replace(/\s/g, ' ')).toContain('R$ 1.234,56')
    expect(first!.textContent).not.toContain('Bloqueada')
    expect(second!.textContent).toContain('Casa')
    expect(second!.textContent).toContain('Bloqueada desde 22/12/2026, 12:30')
    expect(requests).toEqual([`/v1/customers/${id}`])
  })

  it('sem segundo fator e sem carteira', async () => {
    answer({ ...detail, second_factor_enabled: false, wallets: [] })
    await page()
    expect(text()).toContain('Segundo fatorDesligado')
    expect(screen.getByRole('heading', { name: 'Este cliente ainda não tem carteira.' })).toBeTruthy()
  })

  it.each([
    [404, 'not_found'],
    [400, 'invalid_request'],
  ])('%i %s: mensagem do servidor e a volta para a busca', async (status, code) => {
    problem('/customers/:userId', status, code)
    const app = open(`/clientes/${id}`)
    expect((await screen.findByRole('alert')).textContent).toContain(`Mensagem de ${code}.`)
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Cliente')
    expect(screen.queryByRole('button', { name: 'Atualizar' })).toBeNull()
    await app.user.click(screen.getByRole('link', { name: 'Voltar à busca' }))
    await h1('Clientes')
  })

  it('outra falha deixa pedir de novo pelo "Atualizar"', async () => {
    problem('/customers/:userId', 503, 'temporarily_unavailable')
    const app = open(`/clientes/${id}`)
    await screen.findByRole('alert')
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Cliente')
    expect(screen.queryByRole('link', { name: 'Voltar à busca' })).toBeNull()
    server.resetHandlers()
    await app.user.click(update())
    await screen.findByText('ana@exemplo.test')
    expect(screen.queryByRole('alert')).toBeNull()
    expect(requests).toHaveLength(2)
  })

  it('"Atualizar" repete o pedido; se falhar, avisa', async () => {
    answer(detail)
    const app = await page()
    answer({ ...detail, daily_used_cents: 9900 })
    await app.user.click(update())
    await waitFor(() => expect(text()).toContain('Usado hojeR$ 99,00'))
    expect(requests).toHaveLength(2)

    problem('/customers/:userId', 429, 'rate_limited', { retryAfter: 30 })
    await app.user.click(update())
    const alert = await screen.findByRole('alert')
    expect(alert.textContent).toContain('Mensagem de rate_limited.')
    expect(requests).toHaveLength(3)
    // Junto do botão, depois dos dados: no fim da página, um aviso no topo não seria visto.
    expect(follows(screen.getByRole('list', { name: 'Carteiras' }), alert)).toBe(true)
    expect(follows(alert, update())).toBe(true)
  })

  it('"Atualizar" que volta "não encontrado" tira os dados da tela', async () => {
    answer(detail)
    const app = await page()
    problem('/customers/:userId', 404, 'not_found')
    await app.user.click(update())
    expect((await screen.findByRole('alert')).textContent).toContain('Mensagem de not_found.')
    expect(screen.queryByText('ana@exemplo.test')).toBeNull()
    expect(screen.queryByRole('list', { name: 'Carteiras' })).toBeNull()
    expect(screen.getByRole('link', { name: 'Voltar à busca' })).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Atualizar' })).toBeNull()
  })

  it('sair da página tira o cliente do cache', async () => {
    const app = await page()
    expect(app.client.getQueryCache().getAll()).toHaveLength(1)
    // Continua dentro do portão: não é ele que limpa.
    await act(() => app.router.navigate('/clientes'))
    await waitFor(() => expect(app.client.getQueryCache().getAll()).toEqual([]))
  })

  it('no StrictMode a chegada faz um pedido só', async () => {
    open(`/clientes/${id}`, { strict: true })
    await screen.findByText('ana@exemplo.test')
    expect(requests).toEqual([`/v1/customers/${id}`])
  })
})

describe('nenhum pedido sozinho', () => {
  const idle = () => act(() => vi.advanceTimersByTimeAsync(10 * 60_000))
  const network = (status: 'offline' | 'online') => act(async () => void window.dispatchEvent(new Event(status)))
  async function everything() {
    await idle()
    await act(async () => void document.dispatchEvent(new Event('visibilitychange', { bubbles: true })))
    await act(async () => void window.dispatchEvent(new Event('focus')))
    await network('offline')
    await network('online')
    await act(() => vi.advanceTimersByTimeAsync(1000))
  }

  it('a busca não se repete com o tempo, o foco ou a rede', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const app = open('/clientes')
    await search(app, 'ana@exemplo.test')
    await screen.findByRole('link', { name: /Ana Fictícia/ })
    await everything()
    expect(await screen.findByRole('link', { name: /Ana Fictícia/ })).toBeTruthy()
    expect(requests).toHaveLength(1)
  })

  it('a página não se repete com o tempo, o foco ou a rede', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    await page()
    await everything()
    expect(await h1('Cliente')).toBeTruthy()
    expect(requests).toHaveLength(1)
  })

  it('sem rede, "Atualizar" falha na hora e nada sai quando ela volta', async () => {
    const app = await page()
    server.use(http.get('*/v1/customers/:userId', () => HttpResponse.error()))
    await network('offline')
    try {
      await app.user.click(update())
      expect((await screen.findByRole('alert')).textContent).toContain('Sem resposta do servidor.')
    } finally {
      await network('online')
    }
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)))
    expect(requests).toHaveLength(2)
  })
})

it('depois de entrar, buscar, abrir a página e sair, o navegador não guarda nada', async () => {
  const app = open('/entrar')
  await app.user.type(screen.getByLabelText('E-mail'), 'admin@exemplo.test')
  await app.user.type(screen.getByLabelText('Senha'), 'uma senha comprida')
  await app.user.click(screen.getByRole('button', { name: 'Entrar' }))
  await app.user.type(await screen.findByLabelText('Código'), '123456')
  await app.user.click(screen.getByRole('button', { name: 'Continuar' }))
  await search(app, 'ana@exemplo.test')
  await app.user.click(await screen.findByRole('link', { name: /Ana Fictícia/ }))
  await screen.findByText('Principal')
  await app.user.click(screen.getByRole('button', { name: 'Sair' }))
  await h1('Entrar')
  expect([localStorage.length, sessionStorage.length]).toEqual([0, 0])
})

it('bloquear pela página faz a carteira aparecer bloqueada', async () => {
  let frozen_at: string | null = null
  server.use(
    http.get('*/v1/customers/:userId', () => HttpResponse.json({ ...detail, wallets: [{ ...detail.wallets[0]!, frozen_at }] })),
    http.post('*/v1/actions', () => {
      frozen_at = '2026-12-22T15:30:00Z'
      return HttpResponse.json({ status: 'applied' }, { status: 201 })
    }),
  )
  const app = await page()
  expect(text()).not.toContain('Bloqueada')
  await app.user.click(screen.getByRole('button', { name: 'Bloquear Viagem' }))
  const field = screen.getByLabelText('Motivo')
  // O diálogo não pode ficar dentro do <span> da linha.
  expect(field.closest('span')).toBeNull()
  await app.user.type(field, 'Conta invadida.')
  await app.user.click(within(field.closest('dialog')!).getByRole('button', { name: 'Bloquear' }))
  await waitFor(() => expect(text()).toContain('Bloqueada desde 22/12/2026, 12:30'))
  expect(requests).toHaveLength(2)
})

it('com duas carteiras, o diálogo diz em qual age e o pedido leva o id dela', async () => {
  const bodies: unknown[] = []
  answer(detail)
  server.use(
    http.post('*/v1/actions', async ({ request }) => {
      bodies.push(await request.json())
      return HttpResponse.json({ status: 'pending' }, { status: 201 })
    }),
  )
  const app = await page()
  const second = detail.wallets[1]!
  const button = screen.getByRole('button', { name: 'Pedir desbloqueio Casa' })
  expect(button.textContent).toBe('Pedir desbloqueio')
  await app.user.click(button)
  const dialog = screen.getByRole('dialog')
  expect(within(dialog).getByText(second.name)).toBeTruthy()
  expect(within(dialog).getByText(second.id)).toBeTruthy()
  await app.user.type(within(dialog).getByLabelText('Motivo'), 'Conta conferida.')
  await app.user.click(within(dialog).getByRole('button', { name: 'Pedir desbloqueio' }))
  await waitFor(() => expect(bodies).toEqual([{ kind: 'unfreeze_wallet', wallet_id: second.id, reason: 'Conta conferida.' }]))
})

it('enquanto a sessão é reconferida, o diálogo do motivo some junto com a ficha', async () => {
  answer(detail)
  const app = await page()
  await app.user.click(screen.getByRole('button', { name: 'Bloquear Viagem' }))
  const field = within(screen.getByRole('dialog')).getByLabelText<HTMLInputElement>('Motivo')
  await app.user.type(field, 'Conta invadida.')
  let release!: () => void
  const held = new Promise<void>((resolve) => (release = resolve))
  server.use(
    http.get('*/v1/me', async () => {
      await held
      return HttpResponse.json({ id: '019b5170-0a00-7000-8000-000000000001', email: 'admin@exemplo.test', display_name: 'Admin' })
    }),
  )
  // Voltar à aba: outro administrador pode ter entrado neste navegador.
  await act(async () => void window.dispatchEvent(new Event('focus')))
  await waitFor(() => expect(field.closest('[hidden]')).not.toBeNull())
  await act(async () => release())
  await waitFor(() => expect(field.closest('[hidden]')).toBeNull())
  expect(field.closest('dialog')!.open).toBe(true)
  expect(field.value).toBe('Conta invadida.')
})

describe('voltar até a ficha que outro administrador abriu', () => {
  const consulted = () => requests.filter((request) => request === `/v1/customers/${id}`).length
  const settle = () => act(() => new Promise((resolve) => setTimeout(resolve, 50)))
  const ways: [string, () => Promise<ReturnType<typeof open>>][] = [
    [
      'pela busca',
      async () => {
        const app = open('/clientes')
        await search(app, 'ana@exemplo.test')
        await app.user.click(await screen.findByRole('link', { name: /Ana Fictícia/ }))
        return app
      },
    ],
    [
      'por "Ver cliente"',
      async () => {
        const app = open('/atos')
        await app.user.click(await screen.findByRole('button', { name: 'Ver cliente' }))
        return app
      },
    ],
    ['pelo endereço digitado', async () => open(`/clientes/${id}`)],
    [
      'por "Ir para o conteúdo"',
      async () => {
        const app = await page()
        // A âncora cria no histórico uma entrada nova da ficha, sem state.
        await act(() => app.router.navigate({ hash: 'conteudo' }))
        return app
      },
    ],
  ]

  it.each(ways)('aberta %s: quem entra depois não a consulta', async (_, reach) => {
    answer(detail)
    const app = await reach()
    await screen.findByText('ana@exemplo.test')
    await app.user.click(screen.getByRole('link', { name: 'Atos' }))
    await h1('Atos')
    await app.user.click(screen.getByRole('button', { name: 'Sair' }))
    await h1('Entrar')

    server.use(
      http.get('*/v1/me', () =>
        HttpResponse.json({ id: '019b5170-0a00-7000-8000-000000000099', email: 'outra@exemplo.test', display_name: 'Outra' }),
      ),
    )
    await app.user.type(screen.getByLabelText('E-mail'), 'outra@exemplo.test')
    await app.user.type(screen.getByLabelText('Senha'), 'uma senha comprida')
    await app.user.click(screen.getByRole('button', { name: 'Entrar' }))
    await app.user.type(await screen.findByLabelText('Código'), '123456')
    await app.user.click(screen.getByRole('button', { name: 'Continuar' }))
    await h1('Clientes')
    requests.length = 0

    // Voltar, passando pela tela "Entrar", até a ficha; e mais um passo, que na âncora é a outra entrada dela.
    await act(() => app.router.navigate(-2))
    await settle()
    expect(consulted()).toBe(0)
    expect(app.router.state.location.pathname).toBe('/clientes')
    await act(() => app.router.navigate(-1))
    await settle()
    expect(consulted()).toBe(0)
  })

  it('quem abriu a ficha volta e recarrega como antes', async () => {
    answer(detail)
    const app = await page()
    await app.user.click(screen.getByRole('link', { name: 'Atos' }))
    await h1('Atos')
    await act(() => app.router.navigate(-1))
    await screen.findByText('ana@exemplo.test')
    expect(consulted()).toBe(2)
    // F5: a mesma entrada do histórico, em uma página nova.
    const entry = app.router.state.location
    cleanup()
    open(entry)
    await screen.findByText('ana@exemplo.test')
    expect(consulted()).toBe(3)
  })
})
