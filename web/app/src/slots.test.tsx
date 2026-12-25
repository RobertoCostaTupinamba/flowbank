// Os encaixes das frentes precisam estar ligados às rotas com sessão, e só a elas.
import { render, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { expect, it, vi } from 'vitest'
import { routes } from './routes'

vi.mock('./features/auth/SessionGate', () => ({
  SessionGate: ({ children }: { children: ReactNode }) => <div data-testid="gate">{children}</div>,
}))
vi.mock('./features/auth/LogoutButton', () => ({ LogoutButton: () => <span>encaixe-sair</span> }))
vi.mock('./features/notifications/NotificationsBadge', () => ({ NotificationsBadge: () => <span>encaixe-avisos</span> }))

const open = (path: string) => render(<RouterProvider router={createMemoryRouter(routes, { initialEntries: [path] })} />)

it('rota com sessão passa pelo portão e tem os dois encaixes no cabeçalho', () => {
  open('/carteiras')
  expect(screen.getByTestId('gate').contains(screen.getByRole('main'))).toBe(true)
  expect(screen.getByRole('banner').textContent).toContain('encaixe-avisos')
  expect(screen.getByRole('banner').textContent).toContain('encaixe-sair')
})

it('rota pública não tem nenhum', () => {
  open('/entrar')
  expect(screen.queryByTestId('gate')).toBeNull()
  expect(screen.queryByText(/encaixe/)).toBeNull()
})
