// Os encaixes das frentes precisam estar ligados às rotas com sessão, e só a elas.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import { setupServer } from 'msw/node'
import type { ReactNode } from 'react'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { afterAll, beforeAll, expect, it, vi } from 'vitest'
import { handlers } from './mocks/handlers'
import { routes } from './routes'

vi.mock('./features/auth/SessionGate', () => ({
  SessionGate: ({ children }: { children: ReactNode }) => <div data-testid="gate">{children}</div>,
}))
vi.mock('./features/auth/LogoutButton', () => ({ LogoutButton: () => <span>encaixe-sair</span> }))
vi.mock('./features/notifications/NotificationsBadge', () => ({ NotificationsBadge: () => <span>encaixe-avisos</span> }))

const server = setupServer(...handlers)
beforeAll(() => server.listen({ onUnhandledFrame: 'error' }))
afterAll(() => server.close())

const open = (path: string) =>
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <RouterProvider router={createMemoryRouter(routes, { initialEntries: [path] })} />
    </QueryClientProvider>,
  )

it('rota com sessão passa pelo portão e tem os dois encaixes no cabeçalho', async () => {
  open('/carteiras')
  await screen.findByRole('heading', { level: 1, name: 'Carteiras' })
  expect(screen.getByTestId('gate').contains(screen.getByRole('main'))).toBe(true)
  expect(screen.getByRole('banner').textContent).toContain('encaixe-avisos')
  expect(screen.getByRole('banner').textContent).toContain('encaixe-sair')
})

it('rota pública não tem nenhum', async () => {
  open('/entrar')
  // O cabeçalho e o título provam que a tela abriu; sem isso, as ausências passariam com ela quebrada.
  await screen.findByRole('heading', { level: 1, name: 'Entrar' })
  expect(screen.getByRole('banner')).toBeTruthy()
  expect(screen.queryByTestId('gate')).toBeNull()
  expect(screen.queryByText(/encaixe/)).toBeNull()
})
