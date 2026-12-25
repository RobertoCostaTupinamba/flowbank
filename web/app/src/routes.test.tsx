import { render, screen } from '@testing-library/react'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { describe, expect, it } from 'vitest'
import { routes } from './routes'

const id = '019b5170-0a00-7000-8000-000000000001'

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
  ])('%s abre "%s"', (path, title) => {
    render(<RouterProvider router={createMemoryRouter(routes, { initialEntries: [path] })} />)
    expect(screen.getByRole('heading', { level: 1, name: title })).toBeTruthy()
    expect(screen.getByRole('main')).toBeTruthy()
  })
})
