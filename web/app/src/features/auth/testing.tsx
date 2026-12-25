// Só para os testes das telas da conta: o MSW e a aplicação nas rotas reais, sem o navegador.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { http, HttpResponse } from 'msw'
import { setupServer } from 'msw/node'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { afterAll, afterEach, beforeAll } from 'vitest'
import { handlers } from '../../mocks/handlers'
import { routes } from '../../routes'

export function setup() {
  const server = setupServer(...handlers)
  beforeAll(() => server.listen({ onUnhandledFrame: 'error' }))
  afterEach(() => {
    server.resetHandlers()
    localStorage.clear()
  })
  afterAll(() => server.close())
  return server
}

export function open(path: string) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const router = createMemoryRouter(routes, { initialEntries: [path] })
  const { unmount } = render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return { client, router, unmount, user: userEvent.setup() }
}

// Resposta de erro no formato do contrato.
export function problem(
  method: 'get' | 'post' | 'put' | 'delete',
  path: string,
  status: number,
  code: string,
  extra: { fields?: Record<string, string>; retryAfter?: number; once?: boolean } = {},
) {
  return http[method](
    `*/v1${path}`,
    () =>
      HttpResponse.json(
        { title: `Mensagem de ${code}.`, status, code, fields: extra.fields },
        { status, headers: extra.retryAfter ? { 'Retry-After': String(extra.retryAfter) } : {} },
      ),
    { once: extra.once },
  )
}
