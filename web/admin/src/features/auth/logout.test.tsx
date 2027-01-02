import { QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { http, HttpResponse } from 'msw'
import { setupServer } from 'msw/node'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { afterAll, afterEach, beforeAll, describe, expect, it } from 'vitest'
import { handlers } from '../../mocks/handlers'
import { createQueryClient } from '../../queryClient'
import { routes } from '../../routes'

const server = setupServer(...handlers)
beforeAll(() => server.listen({ onUnhandledFrame: 'error' }))
// Outra janela do mesmo navegador: o que ela ouve e o que ela manda.
let other: BroadcastChannel
let heard: unknown[] = []
afterEach(() => {
  server.resetHandlers()
  other?.close()
})
afterAll(() => server.close())

const ANOTHER = '019b5170-0a00-7000-8000-000000000002'
const me = { id: '019b5170-0a00-7000-8000-000000000001', email: 'admin@exemplo.test', display_name: 'Admin' }
const h1 = (name: string) => screen.findByRole('heading', { level: 1, name })
const title = () => screen.queryByRole('heading', { level: 1 })?.textContent
const pause = () => act(() => new Promise((resolve) => setTimeout(resolve, 150)))
const refused = () => HttpResponse.json({ title: 'x', status: 401, code: 'unauthenticated' }, { status: 401 })
const done = () => new HttpResponse(null, { status: 204 })
const down = () => HttpResponse.json({ title: 'x', status: 503, code: 'temporarily_unavailable' }, { status: 503 })

function listen() {
  heard = []
  other = new BroadcastChannel('flowbank.admin.logout')
  other.onmessage = ({ data }) => void heard.push(data)
}

// Como o servidor e o navegador: senha e código gravam o cookie, a resposta do Sair o apaga, e sem ele o /me é 401.
function cookie() {
  const jar = { session: 'full' as 'none' | 'half' | 'full', posts: 0, person: me }
  const grants = (session: 'half' | 'full') => () => {
    jar.posts++
    jar.session = session
    return HttpResponse.json({ stage: session === 'half' ? 'second_factor' : 'full' })
  }
  server.use(
    http.get('*/v1/me', () => (jar.session === 'full' ? HttpResponse.json(jar.person) : refused())),
    http.post('*/v1/sessions', grants('half')),
    http.post('*/v1/sessions/current/second-factor', () => (jar.session === 'none' ? refused() : grants('full')())),
  )
  return jar
}

// Segura a resposta do Sair até o teste soltar.
function holdLogout(response: () => Response) {
  let release!: () => void
  const gate = new Promise<void>((resolve) => (release = resolve))
  const logout = { calls: 0, release: () => act(async () => release()) }
  server.use(
    http.delete('*/v1/sessions/current', async () => {
      logout.calls++
      await gate
      return response()
    }),
  )
  return logout
}

async function inside() {
  const client = createQueryClient()
  const router = createMemoryRouter(routes, { initialEntries: ['/clientes'] })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  await h1('Clientes')
  // Sem prazo de descarte: só o portão pode tirá-lo da memória.
  client.setQueryDefaults(['clientes'], { gcTime: Infinity })
  client.setQueryData(['clientes'], ['dado interno'])
  return { client, router, user: userEvent.setup() }
}
type App = Awaited<ReturnType<typeof inside>>

const leave = ({ user }: App) => user.click(screen.getByRole('button', { name: 'Sair' }))

async function password({ router, user }: App) {
  await act(() => router.navigate('/entrar'))
  await user.type(screen.getByLabelText('E-mail'), 'admin@exemplo.test')
  await user.type(screen.getByLabelText('Senha'), 'uma senha comprida')
  await user.click(screen.getByRole('button', { name: 'Entrar' }))
}
async function code({ router, user }: App) {
  if (title() !== 'Código de acesso') await act(() => router.navigate('/entrar/codigo'))
  await user.type(screen.getByLabelText('Código'), '123456')
  await user.click(screen.getByRole('button', { name: 'Continuar' }))
}

describe('"Sair" com a resposta a caminho', () => {
  async function leaveSlowly(response: () => Response) {
    const jar = cookie()
    const logout = holdLogout(() => {
      const answer = response()
      // Só a resposta que apaga o cookie, como a do servidor; a 503 não apaga.
      if (answer.status !== 503) jar.session = 'none'
      return answer
    })
    const app = await inside()
    await leave(app)
    await waitFor(() => expect(logout.calls).toBe(1))
    return { app, jar, logout }
  }
  // Entrou, e continua dentro depois de o portão perguntar quem é.
  async function stayedIn() {
    await h1('Clientes')
    await pause()
    expect(title()).toBe('Clientes')
  }

  it.each([
    ['204', done],
    ['401', refused],
    ['503', down],
  ])('quem entra antes da resposta (%s): a senha só sai depois dela, e a pessoa fica dentro', async (_, response) => {
    const { app, jar, logout } = await leaveSlowly(response)
    await password(app)
    await pause()
    expect(jar.posts).toBe(0)
    await logout.release()
    await h1('Código de acesso')
    await code(app)
    await stayedIn()
    expect(jar.posts).toBe(2)
  })

  it('o código também espera a resposta do Sair', async () => {
    const { app, jar, logout } = await leaveSlowly(down)
    await code(app)
    await pause()
    expect(jar.posts).toBe(0)
    await logout.release()
    await stayedIn()
    expect(jar.posts).toBe(1)
  })

  it('outra pessoa entrou em outra janela e o Sair voltou 401: não repete, e o aviso é só para as janelas de quem saiu', async () => {
    listen()
    const jar = cookie()
    const logout = holdLogout(refused)
    const app = await inside()
    await leave(app)
    await waitFor(() => expect(logout.calls).toBe(1))
    jar.person = { ...me, id: ANOTHER }
    await logout.release()
    await h1('Entrar')
    await pause()
    expect(logout.calls).toBe(1)
    expect(heard).toEqual([me.id])
  })
})

describe('"Sair" vale para as outras janelas', () => {
  it('o aviso de outra janela limpa esta na hora, sem aviso de sessão encerrada', async () => {
    listen()
    const app = await inside()
    await act(() => other.postMessage(null))
    await h1('Entrar')
    expect(screen.queryByRole('alert')).toBeNull()
    await waitFor(() => expect(app.client.getQueryCache().getAll()).toEqual([]))
  })

  it('o aviso da saída de uma pessoa não derruba a janela de outra', async () => {
    listen()
    await inside()
    await act(() => other.postMessage(ANOTHER))
    await pause()
    expect(title()).toBe('Clientes')
    await act(() => other.postMessage(me.id))
    await h1('Entrar')
  })

  it('o Sair que precisou ser repetido avisa as outras do mesmo jeito', async () => {
    listen()
    server.use(http.delete('*/v1/sessions/current', refused, { once: true }), http.delete('*/v1/sessions/current', done))
    const app = await inside()
    server.use(http.get('*/v1/me', () => HttpResponse.json(me)))
    await leave(app)
    await h1('Entrar')
    await waitFor(() => expect(heard).toEqual([null]))
  })

  it.each([
    ['204', done],
    ['401', refused],
  ])('sair (%s) avisa as outras, sem gravar nada no navegador', async (_, response) => {
    listen()
    const jar = cookie()
    server.use(
      http.delete('*/v1/sessions/current', () => {
        jar.session = 'none'
        return response()
      }),
    )
    const app = await inside()
    await leave(app)
    await h1('Entrar')
    await waitFor(() => expect(heard).toEqual([null]))
    expect(localStorage.length).toBe(0)
    expect(sessionStorage.length).toBe(0)
  })

  it('sair que falha não avisa ninguém', async () => {
    listen()
    server.use(http.delete('*/v1/sessions/current', down))
    const app = await inside()
    await leave(app)
    await screen.findByRole('alert')
    await pause()
    expect(heard).toEqual([])
    expect(title()).toBe('Clientes')
  })
})
