import { QueryClientProvider, useQuery, type QueryClient } from '@tanstack/react-query'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { http, HttpResponse } from 'msw'
import { setupServer } from 'msw/node'
import { createMemoryRouter, RouterProvider, type RouteObject } from 'react-router'
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import { api } from '../../api'
import { handlers } from '../../mocks/handlers'
import { createQueryClient } from '../../queryClient'
import { routes } from '../../routes'

const server = setupServer(...handlers)
// Todo pedido que saiu, para provar o que NÃO saiu.
const requests: string[] = []
beforeAll(() => {
  server.listen({ onUnhandledFrame: 'error' })
  server.events.on('request:start', ({ request }) => void requests.push(`${request.method} ${new URL(request.url).pathname}`))
})
afterEach(() => {
  server.resetHandlers()
  vi.useRealTimers()
  vi.unstubAllGlobals()
})
afterAll(() => server.close())

const ENDED = 'Sua sessão terminou. Entre de novo para continuar.'
const h1 = (name: string) => screen.findByRole('heading', { level: 1, name })
const shown = (node: Element) => node.isConnected && !node.closest('[hidden]')
// A limpeza é um efeito do React e pode rodar depois de o "Entrar" já estar na tela.
const cleared = (app: { client: QueryClient }) => waitFor(() => expect(app.client.getQueryCache().getAll()).toEqual([]))

function open(path: string, table = routes) {
  const client = createQueryClient()
  const router = createMemoryRouter(table, { initialEntries: [path] })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return { client, router, user: userEvent.setup() }
}

// Dentro, com um dado "de tela" na memória.
async function inside() {
  const app = open('/clientes')
  await h1('Clientes')
  // Sem prazo de descarte: só o portão pode tirá-lo da memória.
  app.client.setQueryDefaults(['clientes'], { gcTime: Infinity })
  app.client.setQueryData(['clientes'], ['dado interno'])
  requests.length = 0
  return app
}

const problem = (method: 'get' | 'post' | 'delete', path: string, status: number, code: string, options?: { once: boolean }) =>
  http[method](`*/v1${path}`, () => HttpResponse.json({ title: `Mensagem de ${code}.`, status, code }, { status }), options)

// Segura o GET /me até o teste soltar.
function holdMe() {
  let release!: () => void
  const gate = new Promise<void>((resolve) => (release = resolve))
  server.use(
    http.get('*/v1/me', async () => {
      await gate
      return HttpResponse.json({ id: '019b5170-0a00-7000-8000-000000000001', email: 'admin@exemplo.test', display_name: 'Admin' })
    }),
  )
  return () => act(async () => release())
}

const focusWindow = () => act(async () => void window.dispatchEvent(new Event('focus')))
const showTab = () => act(async () => void document.dispatchEvent(new Event('visibilitychange', { bubbles: true })))

const value = (label: string) => screen.getByLabelText<HTMLInputElement>(label).value

async function login() {
  const app = open('/entrar')
  await app.user.type(screen.getByLabelText('E-mail'), 'admin@exemplo.test')
  await app.user.type(screen.getByLabelText('Senha'), 'uma senha comprida')
  await app.user.click(screen.getByRole('button', { name: 'Entrar' }))
  return app
}
async function sendCode(app: Awaited<ReturnType<typeof login>>, code: string) {
  await app.user.type(screen.getByLabelText('Código'), code)
  await app.user.click(screen.getByRole('button', { name: 'Continuar' }))
}

function Probe() {
  const { data } = useQuery({ queryKey: ['deposits'], queryFn: async () => (await api.GET('/deposits')).data! })
  return <p>{data ? 'dado na tela' : 'buscando'}</p>
}
const withProbe = routes.map((group) =>
  group.children?.some((route) => route.path === '/clientes')
    ? ({ ...group, children: [...group.children, { path: '/sonda', element: <Probe /> }] } as RouteObject)
    : group,
)

describe('entrar', () => {
  it('manda e-mail e senha, depois o código, e abre os clientes sem guardar nada', async () => {
    const bodies: unknown[] = []
    server.use(
      http.post('*/v1/sessions', async ({ request }) => {
        bodies.push(await request.json())
        return HttpResponse.json({ stage: 'second_factor' })
      }),
      http.post('*/v1/sessions/current/second-factor', async ({ request }) => {
        bodies.push(await request.json())
        return HttpResponse.json({ stage: 'full' })
      }),
    )
    const app = await login()
    await h1('Código de acesso')
    expect(
      screen.getByText(
        'Digite o código do aplicativo autenticador. Se perdeu o aparelho, use um código de recuperação. Sem nenhum dos dois, a conta só volta pelo terminal do servidor.',
      ),
    ).toBeTruthy()
    await sendCode(app, 'abcd-efgh 2345')
    await h1('Clientes')
    expect(app.router.state.location.pathname).toBe('/clientes')
    expect(bodies).toEqual([{ email: 'admin@exemplo.test', password: 'uma senha comprida' }, { code: 'abcd-efgh 2345' }])
    expect([localStorage.length, sessionStorage.length]).toEqual([0, 0])
    // Voltar não reabre a tela do código.
    await act(() => app.router.navigate(-1))
    await h1('Entrar')
  })

  it('senha recusada: a senha sai da tela e do cache', async () => {
    server.use(problem('post', '/sessions', 401, 'invalid_credentials'))
    const app = await login()
    expect((await screen.findByRole('alert')).textContent).toContain('Mensagem de invalid_credentials.')
    expect(value('Senha')).toBe('')
    expect(app.client.getMutationCache().getAll()).toEqual([])
  })

  it('código recusado: o código sai da tela', async () => {
    server.use(problem('post', '/sessions/current/second-factor', 401, 'invalid_code'))
    const app = await login()
    await h1('Código de acesso')
    await sendCode(app, '123456')
    expect((await screen.findByRole('alert')).textContent).toContain('Mensagem de invalid_code.')
    expect(value('Código')).toBe('')
  })

  it('sessão pela metade encerrada volta para entrar, com o aviso', async () => {
    server.use(problem('post', '/sessions/current/second-factor', 401, 'unauthenticated'))
    const app = await login()
    await h1('Código de acesso')
    await sendCode(app, '123456')
    await h1('Entrar')
    expect(screen.getByRole('alert').textContent).toBe(ENDED)
    expect(app.router.state.location.state).toBeNull()
  })
})

describe('portão da sessão', () => {
  it('nada interno aparece antes do GET /me', async () => {
    const release = holdMe()
    open('/clientes')
    expect(await screen.findByRole('status', { name: 'Carregando' })).toBeTruthy()
    expect(screen.queryByRole('heading')).toBeNull()
    expect(screen.queryByRole('navigation')).toBeNull()
    await release()
    await h1('Clientes')
  })

  it('401 na chegada leva ao login sem aviso', async () => {
    server.use(problem('get', '/me', 401, 'unauthenticated'))
    const app = open('/clientes')
    await h1('Entrar')
    expect(app.router.state.location.pathname).toBe('/entrar')
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('401 em outro pedido limpa os dados e avisa quem estava dentro', async () => {
    const app = await inside()
    server.use(problem('get', '/deposits', 401, 'unauthenticated'), problem('get', '/me', 401, 'unauthenticated'))
    await act(() => api.GET('/deposits').catch(() => {}))
    await h1('Entrar')
    expect(screen.getByRole('alert').textContent).toBe(ENDED)
    await cleared(app)
  })

  it('um 401 de passagem, na troca do token, não encerra a sessão', async () => {
    const app = await inside()
    server.use(problem('get', '/deposits', 401, 'unauthenticated'), problem('get', '/me', 401, 'unauthenticated', { once: true }))
    await act(() => api.GET('/deposits').catch(() => {}))
    // Passa da pausa entre as duas conferências: um pedido a mais já teria saído.
    await act(() => new Promise((resolve) => setTimeout(resolve, 200)))
    await waitFor(() => expect(shown(screen.getByRole('heading', { level: 1, name: 'Clientes' }))).toBe(true))
    expect(app.client.getQueryData(['clientes'])).toBeTruthy()
    expect(requests).toEqual(['GET /v1/deposits', 'GET /v1/me', 'GET /v1/me'])
  })

  it('a segunda conferência espera a escrita em voo terminar', async () => {
    await inside()
    // A confirmação do código troca o token: até ela responder, o GET /me leva o anterior.
    let rotated = false
    let release!: () => void
    const gate = new Promise<void>((resolve) => (release = resolve))
    server.use(
      problem('get', '/deposits', 401, 'unauthenticated'),
      http.post('*/v1/sessions/current/step-up', async () => {
        await gate
        rotated = true
        return HttpResponse.json({ stage: 'full' })
      }),
      http.get('*/v1/me', () =>
        rotated
          ? HttpResponse.json({ id: '019b5170-0a00-7000-8000-000000000001', email: 'admin@exemplo.test', display_name: 'Admin' })
          : HttpResponse.json({ title: 'Entre.', status: 401, code: 'unauthenticated' }, { status: 401 }),
      ),
    )
    const write = api.POST('/sessions/current/step-up', { body: { code: '123456' } })
    await act(() => api.GET('/deposits').catch(() => {}))
    await act(() => new Promise((resolve) => setTimeout(resolve, 200)))
    expect(requests.filter((request) => request === 'GET /v1/me')).toHaveLength(1)
    await act(async () => {
      release()
      await write
    })
    await waitFor(() => expect(shown(screen.getByRole('heading', { level: 1, name: 'Clientes' }))).toBe(true))
    expect(requests.filter((request) => request === 'GET /v1/me')).toHaveLength(2)
  })

  it('o 401 repetido só encerra depois da segunda conferência', async () => {
    const app = await inside()
    server.use(problem('get', '/deposits', 401, 'unauthenticated'), problem('get', '/me', 401, 'unauthenticated'))
    await act(() => api.GET('/deposits').catch(() => {}))
    await h1('Entrar')
    expect(screen.getByRole('alert').textContent).toBe(ENDED)
    await cleared(app)
    expect(requests).toEqual(['GET /v1/deposits', 'GET /v1/me', 'GET /v1/me'])
  })

  it('401 de código errado não encerra a sessão', async () => {
    await inside()
    server.use(problem('post', '/sessions/current/step-up', 401, 'invalid_code'))
    await act(() => api.POST('/sessions/current/step-up', { body: { code: '000000' } }).catch(() => {}))
    expect(shown(await h1('Clientes'))).toBe(true)
  })

  it('outra falha no GET /me mostra o erro e deixa tentar de novo', async () => {
    server.use(problem('get', '/me', 503, 'temporarily_unavailable'))
    const app = open('/clientes')
    expect((await screen.findByRole('alert')).textContent).toContain('Mensagem de temporarily_unavailable.')
    expect(screen.queryByRole('heading', { level: 1 })).toBeNull()
    server.resetHandlers()
    await app.user.click(screen.getByRole('button', { name: 'Tentar de novo' }))
    await h1('Clientes')
  })

  it.each([
    ['o foco da janela', focusWindow],
    ['a aba à vista', showTab],
  ])('%s confere o /me com a tela escondida, mas montada', async (_, comeBack) => {
    await inside()
    const title = screen.getByRole('heading', { level: 1 })
    const button = screen.getByRole('button', { name: 'Sair' })
    button.focus()
    const release = holdMe()
    await comeBack()
    await waitFor(() => expect(shown(title)).toBe(false))
    expect(title.isConnected).toBe(true)
    button.blur() // o navegador tira o foco do que é escondido; o jsdom não
    await release()
    await waitFor(() => expect(shown(title)).toBe(true))
    expect(document.activeElement).toBe(button)
    expect(requests).toEqual(['GET /v1/me'])
  })

  it('voltar à aba ou à rede não refaz as consultas da tela: só o /me sai', async () => {
    open('/sonda', withProbe)
    await screen.findByText('dado na tela')
    requests.length = 0
    await showTab()
    await act(async () => {
      window.dispatchEvent(new Event('offline'))
      window.dispatchEvent(new Event('online'))
    })
    await waitFor(() => expect(shown(screen.getByText('dado na tela'))).toBe(true))
    expect(requests).toEqual(['GET /v1/me'])
  })

  it.each(['/entrar', '/nao-existe'])('sair do portão por %s tira os dados da memória', async (path) => {
    const app = await inside()
    await act(() => app.router.navigate(path))
    expect(app.client.getQueryCache().getAll()).toEqual([])
  })

  it('voltar de novo durante a conferência faz valer a resposta mais nova', async () => {
    const replace = vi.fn()
    vi.stubGlobal('location', { ...window.location, origin: window.location.origin, replace })
    await inside()
    const title = screen.getByRole('heading', { level: 1 })
    // O primeiro pedido saiu antes da troca de conta; o segundo, depois.
    const releases: (() => void)[] = []
    let calls = 0
    server.use(
      http.get('*/v1/me', async () => {
        const id = ++calls === 1 ? '019b5170-0a00-7000-8000-000000000001' : '019b5170-0a00-7000-8000-000000000099'
        await new Promise<void>((resolve) => releases.push(resolve))
        return HttpResponse.json({ id, email: 'admin@exemplo.test', display_name: 'Admin' })
      }),
    )
    await focusWindow()
    await waitFor(() => expect(releases).toHaveLength(1))
    await focusWindow()
    await waitFor(() => expect(releases).toHaveLength(2))
    await act(async () => releases[0]!())
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)))
    expect(shown(title)).toBe(false)
    await act(async () => releases[1]!())
    await waitFor(() => expect(replace).toHaveBeenCalledOnce())
    expect(shown(title)).toBe(false)
  })

  it('"Tentar de novo" devolve a rolagem de antes de a tela ser escondida', async () => {
    const app = await inside()
    // O jsdom não rola: um valor gravável no lugar.
    const page = document.documentElement
    Object.defineProperty(page, 'scrollTop', { configurable: true, writable: true, value: 300 })
    server.use(problem('get', '/me', 503, 'temporarily_unavailable'))
    await focusWindow()
    await screen.findByRole('alert')
    page.scrollTop = 0 // a página encurta e o navegador a leva ao topo
    server.resetHandlers()
    await app.user.click(screen.getByRole('button', { name: 'Tentar de novo' }))
    await waitFor(() => expect(shown(screen.getByRole('heading', { level: 1, name: 'Clientes' }))).toBe(true))
    expect(page.scrollTop).toBe(300)
    Reflect.deleteProperty(page, 'scrollTop')
  })

  it('outra pessoa na mesma sessão recarrega na tela inicial, sem consultar cliente', async () => {
    const replace = vi.fn()
    vi.stubGlobal('location', { ...window.location, origin: window.location.origin, replace })
    open('/clientes/019b5170-0a00-7000-8000-000000000001')
    const title = await h1('Cliente')
    server.use(
      http.get('*/v1/me', () =>
        HttpResponse.json({ id: '019b5170-0a00-7000-8000-000000000099', email: 'outra@exemplo.test', display_name: 'Outra' }),
      ),
    )
    await focusWindow()
    await waitFor(() => expect(replace).toHaveBeenCalledExactlyOnceWith('/'))
    expect(shown(title)).toBe(false)
    // A página recarregada começa neste endereço, sem nada em memória.
    cleanup()
    requests.length = 0
    open(replace.mock.calls[0]![0] as string)
    await h1('Clientes')
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)))
    expect(requests.filter((request) => request.includes('/v1/customers'))).toEqual([])
  })
})

describe('inatividade', () => {
  const minutes = (n: number) => act(() => vi.advanceTimersByTimeAsync(n * 60_000))
  // Computador suspenso: o relógio anda, os temporizadores não.
  const suspend = (n: number) => vi.setSystemTime(Date.now() + n * 60_000)
  async function insideWithClock() {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    return inside()
  }
  async function ended(app: Awaited<ReturnType<typeof inside>>) {
    await h1('Entrar')
    expect(screen.getByRole('alert').textContent).toBe(ENDED)
    await cleared(app)
    expect(requests).toEqual([])
  }

  it('aos 14 minutos nada muda; aos 15, os dados somem sem nenhum pedido', async () => {
    const app = await insideWithClock()
    await minutes(14)
    expect(shown(screen.getByRole('heading', { level: 1, name: 'Clientes' }))).toBe(true)
    expect(app.client.getQueryData(['clientes'])).toBeTruthy()
    await minutes(1)
    await ended(app)
    await focusWindow()
    await showTab()
    expect(requests).toEqual([])
  })

  it('a interação recomeça o prazo', async () => {
    const app = await insideWithClock()
    await minutes(10)
    fireEvent.keyDown(document.body, { key: 'Tab' })
    await minutes(10)
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Clientes')
    await minutes(5)
    await ended(app)
  })

  it.each([
    ['o primeiro movimento do ponteiro', async () => void fireEvent.pointerMove(document.body)],
    ['a volta à aba', showTab],
    ['o foco da janela', focusWindow],
  ])('depois de suspenso, %s confere o relógio antes de tudo', async (_, event) => {
    const app = await insideWithClock()
    suspend(20)
    await event()
    await ended(app)
  })

  it('depois do prazo nenhum pedido sai, mesmo antes de o temporizador rodar', async () => {
    const app = await insideWithClock()
    suspend(20)
    await act(() => api.GET('/deposits').catch(() => {}))
    await ended(app)
  })

  it('voltar à aba não conta como interação', async () => {
    const app = await insideWithClock()
    await minutes(10)
    await focusWindow()
    await waitFor(() => expect(shown(screen.getByRole('heading', { level: 1, name: 'Clientes' }))).toBe(true))
    requests.length = 0
    await minutes(5)
    await ended(app)
  })
})

describe('sair', () => {
  async function logout() {
    const app = await inside()
    await app.user.click(screen.getByRole('button', { name: 'Sair' }))
    return app
  }

  it.each([204, 401])('com %i limpa tudo e volta para entrar, sem aviso', async (status) => {
    const app = await inside()
    // Depois de entrar: com o /me em 401 antes, o portão nem abriria.
    if (status === 401)
      server.use(problem('delete', '/sessions/current', 401, 'unauthenticated'), problem('get', '/me', 401, 'unauthenticated'))
    await app.user.click(screen.getByRole('button', { name: 'Sair' }))
    await h1('Entrar')
    expect(screen.queryByRole('alert')).toBeNull()
    await cleared(app)
    expect(requests).toEqual(['DELETE /v1/sessions/current', ...(status === 401 ? ['GET /v1/me', 'GET /v1/me'] : [])])
  })

  it('401 na troca do token: confere a sessão, repete o pedido e sai', async () => {
    server.use(problem('delete', '/sessions/current', 401, 'unauthenticated', { once: true }))
    const app = await logout()
    await h1('Entrar')
    expect(screen.queryByRole('alert')).toBeNull()
    await cleared(app)
    expect(requests).toEqual(['DELETE /v1/sessions/current', 'GET /v1/me', 'DELETE /v1/sessions/current'])
  })

  it('401 também no pedido repetido, com a sessão valendo: avisa e continua dentro', async () => {
    server.use(problem('delete', '/sessions/current', 401, 'unauthenticated'))
    const app = await logout()
    expect((await screen.findByRole('alert')).textContent).toContain('Não foi possível sair. Tente de novo.')
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Clientes')
    expect(app.client.getQueryData(['clientes'])).toBeTruthy()
    expect(screen.getByRole<HTMLButtonElement>('button', { name: 'Sair' }).disabled).toBe(false)
    expect(requests).toEqual(['DELETE /v1/sessions/current', 'GET /v1/me', 'DELETE /v1/sessions/current'])
  })

  it('a conferência depois do 401 falha: avisa e continua dentro', async () => {
    const app = await inside()
    server.use(problem('delete', '/sessions/current', 401, 'unauthenticated'), problem('get', '/me', 503, 'temporarily_unavailable'))
    await app.user.click(screen.getByRole('button', { name: 'Sair' }))
    expect((await screen.findByRole('alert')).textContent).toContain('Mensagem de temporarily_unavailable.')
    expect(app.client.getQueryData(['clientes'])).toBeTruthy()
    expect(requests).toEqual(['DELETE /v1/sessions/current', 'GET /v1/me'])
  })

  it.each([
    [403, 'cross_origin'],
    [503, 'temporarily_unavailable'],
  ])('%i %s: avisa e continua dentro', async (status, code) => {
    server.use(problem('delete', '/sessions/current', status, code))
    const app = await logout()
    expect((await screen.findByRole('alert')).textContent).toContain(`Mensagem de ${code}.`)
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Clientes')
    expect(app.client.getQueryData(['clientes'])).toBeTruthy()
  })
})
