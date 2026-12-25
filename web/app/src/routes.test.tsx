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

describe('rotas do cliente', () => {
  it.each([
    ['/', 'Visão geral'],
    ['/entrar', 'Entrar'],
    ['/entrar/codigo', 'Código de acesso'],
    ['/cadastro', 'Criar conta'],
    ['/seguranca', 'Segurança'],
    ['/seguranca/segundo-fator', 'Segundo fator'],
    ['/carteiras', 'Carteiras'],
    [`/carteiras/${id}`, 'Carteira'],
    [`/carteiras/${id}/extrato`, 'Extrato'],
    ['/depositos', 'Depósitos'],
    ['/depositos/novo', 'Novo depósito'],
    [`/depositos/${id}`, 'Depósito'],
    ['/transferir', 'Transferir'],
    ['/transacoes', 'Histórico'],
    [`/transacoes/${id}`, 'Transação'],
    ['/avisos', 'Avisos'],
    ['/estornos', 'Estornos'],
    [`/transacoes/${id}/estorno`, 'Pedir estorno'],
    ['/limite', 'Limite diário'],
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
