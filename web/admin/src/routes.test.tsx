import { render, screen } from '@testing-library/react'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { describe, expect, it } from 'vitest'
import { routes } from './routes'

const id = '019b5170-0a00-7000-8000-000000000001'

describe('rotas do administrador', () => {
  it.each([
    ['/', 'Situação do sistema'],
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
  ])('%s abre "%s"', (path, title) => {
    render(<RouterProvider router={createMemoryRouter(routes, { initialEntries: [path] })} />)
    expect(screen.getByRole('heading', { level: 1, name: title })).toBeTruthy()
    expect(screen.getByRole('main')).toBeTruthy()
  })
})
