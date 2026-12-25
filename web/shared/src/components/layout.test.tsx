import { render, screen } from '@testing-library/react'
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

describe('título da aba', () => {
  it.each([
    [undefined, 'Visão geral · FlowBank'],
    ['Administração FlowBank', 'Visão geral · Administração FlowBank'],
  ])('sufixo %s', (suffix, title) => {
    view(suffix)
    expect([...document.querySelectorAll('title')].at(-1)?.textContent).toBe(title)
  })
})
