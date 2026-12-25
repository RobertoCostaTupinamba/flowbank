import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { describe, expect, it } from 'vitest'
import { Layout, Screen } from './index'

const links = [
  { to: '/', label: 'Visão geral' },
  { to: '/carteiras', label: 'Carteiras' },
]

const view = (titleSuffix?: string) =>
  render(
    <RouterProvider
      router={createMemoryRouter([
        {
          element: <Layout name="FlowBank" links={links} notice={<p>pendência</p>} titleSuffix={titleSuffix} />,
          children: [
            { path: '/', element: <Screen title="Visão geral" /> },
            { path: '/carteiras', element: <p>lista</p> },
          ],
        },
      ])}
    />,
  )

describe('menu', () => {
  it('abre e fecha por um botão com estado, e fecha ao escolher', async () => {
    const user = userEvent.setup()
    view()
    const button = screen.getByRole('button', { name: 'Menu' })
    const list = document.getElementById(button.getAttribute('aria-controls')!)!
    expect(button.getAttribute('aria-expanded')).toBe('false')
    // Fechado só na tela estreita: a classe some a partir de `sm`.
    expect(list.className.split(' ')).toContain('hidden')
    await user.click(button)
    expect(button.getAttribute('aria-expanded')).toBe('true')
    expect(list.className.split(' ')).not.toContain('hidden')
    await user.click(screen.getByRole('link', { name: 'Carteiras' }))
    expect(button.getAttribute('aria-expanded')).toBe('false')
  })

  it('o aviso fica entre o cabeçalho e o conteúdo', () => {
    view()
    const main = screen.getByRole('main')
    expect(main.firstElementChild?.textContent).toBe('pendência')
  })
})

describe('menu só com teclado', () => {
  const setup = () => {
    const router = createMemoryRouter(
      [{ element: <Layout name="FlowBank" links={links} />, children: [{ path: '*', element: <p>tela</p> }] }],
      { initialEntries: ['/', '/carteiras'] },
    )
    render(<RouterProvider router={router} />)
    return { router, button: screen.getByRole('button', { name: 'Menu' }), user: userEvent.setup() }
  }

  it('fecha quando o histórico muda a tela', async () => {
    const { router, button, user } = setup()
    button.focus()
    await user.keyboard(' ')
    expect(button.getAttribute('aria-expanded')).toBe('true')
    await act(() => router.navigate(-1))
    expect(button.getAttribute('aria-expanded')).toBe('false')
    expect(document.activeElement).toBe(screen.getByRole('main'))
    // Voltar à entrada onde ele foi aberto não o reabre.
    await act(() => router.navigate(1))
    expect(button.getAttribute('aria-expanded')).toBe('false')
  })

  it('no link da própria tela, fecha e devolve o foco ao botão', async () => {
    const { button, user } = setup()
    button.focus()
    await user.keyboard('{Enter}')
    await user.tab()
    await user.tab()
    expect(document.activeElement).toBe(screen.getByRole('link', { name: 'Carteiras' }))
    await user.keyboard('{Enter}')
    expect(button.getAttribute('aria-expanded')).toBe('false')
    expect(document.activeElement).toBe(button)
  })
})

describe('histórico que só muda # ou ?', () => {
  it.each(['/carteiras#conteudo', '/carteiras?pagina=2'])('de %s, o foco da lista fechada vai ao botão', async (entry) => {
    const router = createMemoryRouter(
      [{ element: <Layout name="FlowBank" links={links} />, children: [{ path: '*', element: <p>tela</p> }] }],
      { initialEntries: ['/carteiras', entry] },
    )
    render(<RouterProvider router={router} />)
    const user = userEvent.setup()
    const button = screen.getByRole('button', { name: 'Menu' })
    button.focus()
    await user.keyboard(' ')
    await user.tab()
    await user.tab()
    expect(document.activeElement).toBe(screen.getByRole('link', { name: 'Carteiras' }))
    await act(() => router.navigate(-1))
    expect(button.getAttribute('aria-expanded')).toBe('false')
    expect(document.activeElement).toBe(button)
  })
})

describe('título da aba', () => {
  it.each([
    [undefined, 'Visão geral · FlowBank'],
    ['Administração FlowBank', 'Visão geral · Administração FlowBank'],
  ])('sufixo %s', (suffix, title) => {
    view(suffix)
    expect([...document.querySelectorAll('title')].at(-1)?.textContent).toBe(title)
  })
})
