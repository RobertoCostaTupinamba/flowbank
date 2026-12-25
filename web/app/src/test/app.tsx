// Abre a aplicação do cliente numa rota, como em main.tsx, para os testes de tela.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, fireEvent, render, screen } from '@testing-library/react'
import { setupServer } from 'msw/node'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { vi } from 'vitest'
import { handlers } from '../mocks/handlers'
import { routes } from '../routes'

export const server = setupServer(...handlers)

export function open(path: string) {
  const router = createMemoryRouter(routes, { initialEntries: [path] })
  const view = render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return { ...view, router }
}

export const click = (name: string | RegExp, role: 'button' | 'radio' | 'link' = 'button') =>
  act(async () => {
    fireEvent.click(screen.getByRole(role, { name }))
  })
export const type = (label: string | RegExp, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } })
// Com vi.useFakeTimers: faz o tempo andar e a tela se atualizar.
export const wait = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms))
