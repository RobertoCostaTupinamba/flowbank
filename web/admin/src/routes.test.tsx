import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import { setupServer } from 'msw/node'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { handlers } from './mocks/handlers'
import { routes } from './routes'

const id = '019b5170-0a00-7000-8000-000000000001'

// Como em main.tsx: as telas das frentes consultam a API.
const server = setupServer(...handlers)
beforeAll(() => server.listen({ onUnhandledFrame: 'error' }))
afterAll(() => server.close())

describe('rotas do administrador', () => {
  it.each([
    ['/', 'Clientes'],
    ['/entrar', 'Entrar'],
    ['/entrar/codigo', 'Código de acesso'],
    ['/conta', 'Minha conta'],
    ['/clientes', 'Clientes'],
    [`/clientes/${id}`, 'Cliente'],
    ['/depositos', 'Depósitos'],
    ['/atos', 'Atos'],
    ['/estornos', 'Estornos'],
    ['/alertas', 'Alertas'],
    ['/nao-existe', 'Página não encontrada'],
  ])('%s abre "%s"', async (path, title) => {
    render(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <RouterProvider router={createMemoryRouter(routes, { initialEntries: [path] })} />
      </QueryClientProvider>,
    )
    expect(await screen.findByRole('heading', { level: 1, name: title })).toBeTruthy()
    expect(screen.getByRole('main')).toBeTruthy()
  })
})

it.each(['/', '/entrar', '/nao-existe'])('o título da aba de %s termina em "· Administração FlowBank"', async (path) => {
  document.head.innerHTML = ''
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <RouterProvider router={createMemoryRouter(routes, { initialEntries: [path] })} />
    </QueryClientProvider>,
  )
  await screen.findByRole('heading', { level: 1 })
  expect(document.title).toMatch(/· Administração FlowBank$/)
})

it('o menu tem Clientes e Atos, e / leva a /clientes', async () => {
  const router = createMemoryRouter(routes, { initialEntries: ['/'] })
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  const menu = await screen.findByRole('navigation', { name: 'Principal' })
  expect([...menu.querySelectorAll('a')].map((link) => link.textContent)).toEqual(['Clientes', 'Atos'])
  expect(router.state.location.pathname).toBe('/clientes')
})
