import { act, render, screen } from '@testing-library/react'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { describe, expect, it, vi } from 'vitest'
import { ErrorScreen, Layout, NotFoundScreen } from './index'

function Broken(): never {
  throw new Error('detalhe interno')
}

const router = (path: string) =>
  createMemoryRouter(
    [
      { element: <Layout name="Público" />, children: [{ path: '/entrar', element: <p>entrar</p> }] },
      {
        element: <Layout name="Sessão" actions={<button>Sair</button>} />,
        errorElement: <ErrorScreen />,
        children: [
          { path: '/', element: <p>início</p> },
          // eslint-disable-next-line jsx-a11y/no-autofocus
          { path: '/codigo', element: <input aria-label="Código" autoFocus /> },
          { path: '/quebra', element: <Broken /> },
          { path: '*', element: <NotFoundScreen /> },
        ],
      },
    ],
    { initialEntries: [path] },
  )

describe('troca de tela', () => {
  // Precisa ser o primeiro: é o carregamento inicial.
  it('não mexe no foco ao carregar e o leva ao conteúdo ao navegar, também entre layouts', async () => {
    const r = router('/entrar')
    render(<RouterProvider router={r} />)
    expect(document.activeElement).toBe(document.body)
    await act(() => r.navigate('/'))
    expect(document.activeElement).toBe(screen.getByRole('main'))
    screen.getByRole('button', { name: 'Sair' }).focus()
    await act(() => r.navigate('/outra'))
    expect(document.activeElement).toBe(screen.getByRole('main'))
  })
})

describe('troca de tela com campo em foco', () => {
  it('não tira o foco de um campo com autoFocus', async () => {
    const r = router('/')
    render(<RouterProvider router={r} />)
    await act(() => r.navigate('/codigo'))
    expect(document.activeElement).toBe(screen.getByRole('textbox', { name: 'Código' }))
  })
})

describe('telas de saída', () => {
  it('a não encontrada leva de volta', () => {
    render(<RouterProvider router={router('/nada')} />)
    expect(screen.getByRole('link', { name: 'Voltar ao início' }).getAttribute('href')).toBe('/')
  })

  it('falha ao desenhar aparece em português, sem detalhe interno', () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    render(<RouterProvider router={router('/quebra')} />)
    expect(screen.getByRole('heading', { level: 1, name: 'Algo deu errado' })).toBeTruthy()
    expect(screen.getByRole('main').textContent).not.toContain('detalhe interno')
    expect(screen.getByRole('link', { name: 'Voltar ao início' })).toBeTruthy()
  })
})
