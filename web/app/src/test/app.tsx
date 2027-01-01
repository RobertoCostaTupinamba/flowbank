// Abre a aplicação do cliente numa rota, como em main.tsx, para os testes de tela.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, fireEvent, render, screen } from '@testing-library/react'
import { setupServer } from 'msw/node'
import { StrictMode } from 'react'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { vi } from 'vitest'
import { handlers } from '../mocks/handlers'
import type { Pending } from '../pending/store'
import { routes } from '../routes'

export const server = setupServer(...handlers)

export function open(path: string) {
  const router = createMemoryRouter(routes, { initialEntries: [path] })
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const view = render(
    <StrictMode>
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </StrictMode>,
  )
  return { ...view, router }
}

export const click = (name: string | RegExp, role: 'button' | 'radio' | 'link' = 'button') =>
  act(async () => {
    fireEvent.click(screen.getByRole(role, { name }))
  })
export const type = (label: string | RegExp, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } })
// Com vi.useFakeTimers: faz o tempo andar e a tela se atualizar.
// O SessionGate monta a tela depois do GET /me: os primeiros instantes vão em voltas separadas.
export async function wait(ms: number) {
  let left = ms
  for (; left > 1 && ms - left < 3; left--) await act(() => vi.advanceTimersByTimeAsync(1))
  await act(() => vi.advanceTimersByTimeAsync(left))
}

// O que outra aba (ou uma visita anterior) deixou guardado, com um envio que esta página não fez.
export const walletB = '019b5170-0a00-7000-8000-0000000000b2'
export function storeFromOtherTab(
  userId: string,
  over: Partial<Omit<Pending, 'route' | 'body'>> & { body?: object; route?: string } = {},
): Pending {
  const pending = {
    key: '019b5170-0a00-7000-8000-0000000000aa',
    route: '/transfers',
    body: { source_wallet_id: '019b5170-0a00-7000-8000-000000000001', destination_wallet_id: walletB, amount_cents: 1500 },
    sentAt: Date.now(),
    attempt: crypto.randomUUID(),
    ...over,
  } as Pending
  const name = `flowbank.pending.${userId}.${pending.key}`
  localStorage.setItem(name, JSON.stringify(pending))
  window.dispatchEvent(new StorageEvent('storage', { key: name }))
  return pending
}
