import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { describe, expect, it, vi } from 'vitest'
import { Amount, Card, EmptyState, ListRow, LoadMore, Question, QuickAction, TextField } from './index'

const inRouter = (element: React.ReactNode) =>
  render(<RouterProvider router={createMemoryRouter([{ path: '/', element }])} />)

describe('TextField', () => {
  it('tem nome, foco visível e o erro ligado ao campo', () => {
    render(<TextField label="E-mail" error="Informe o e-mail." aria-describedby="ajuda" />)
    const input = screen.getByRole('textbox', { name: 'E-mail' })
    expect(input.getAttribute('aria-invalid')).toBe('true')
    expect(input.getAttribute('aria-describedby')).toBe(`ajuda ${screen.getByRole('alert').id}`)
    expect(screen.getByRole('alert').textContent).toBe('Informe o e-mail.')
    expect(input.className).toContain('focus-visible:outline')
  })

  it('sem erro, não marca nem descreve', () => {
    render(<TextField label="Nome" />)
    const input = screen.getByRole('textbox', { name: 'Nome' })
    expect(input.getAttribute('aria-invalid')).toBe('false')
    expect(input.hasAttribute('aria-describedby')).toBe(false)
  })
})

describe('Amount', () => {
  it.each([
    [undefined, 'R$\u00a012,00'],
    ['in' as const, '+ R$\u00a012,00'],
    ['out' as const, '- R$\u00a012,00'],
  ])('direção %s aparece no texto, não só na cor', (direction, text) => {
    const { container } = render(<Amount cents={1200} direction={direction} />)
    expect(container.textContent).toBe(text)
  })

  it('saldo negativo mantém o sinal', () => {
    const { container } = render(<Amount cents={-5} />)
    expect(container.textContent).toBe('-R$\u00a00,05')
  })
})

describe('Card', () => {
  it('mostra o conteúdo', () => {
    render(<Card>saldo</Card>)
    expect(screen.getByText('saldo')).toBeTruthy()
  })
})

describe('QuickAction e ListRow', () => {
  it('o atalho é um link com nome, sem o desenho no nome, e com foco visível', () => {
    inRouter(<QuickAction to="/transferir" icon="transfer" label="Transferir" />)
    const link = screen.getByRole('link', { name: 'Transferir' })
    expect(link.getAttribute('href')).toBe('/transferir')
    expect(link.querySelector('svg')?.getAttribute('aria-hidden')).toBe('true')
    expect(link.className).toContain('focus-visible:outline')
  })

  it('a linha é item de lista; com destino, a linha inteira é o link', () => {
    inRouter(
      <ul>
        <ListRow to="/transacoes/1" title="Depósito" detail="Hoje" end="+ R$ 1,00" />
        <ListRow title="Sem destino" />
      </ul>,
    )
    expect(screen.getAllByRole('listitem')).toHaveLength(2)
    const link = screen.getByRole('link', { name: /Depósito.*Hoje.*R\$ 1,00/ })
    expect(link.getAttribute('href')).toBe('/transacoes/1')
    expect(link.className).toContain('focus-visible:outline')
    expect(screen.getAllByRole('link')).toHaveLength(1)
  })
})

describe('EmptyState', () => {
  it('diz o que falta e dá a saída', () => {
    inRouter(
      <EmptyState title="Você ainda não tem carteira" action={{ to: '/carteiras', label: 'Criar carteira' }}>
        Crie uma para começar.
      </EmptyState>,
    )
    expect(screen.getByRole('heading', { level: 2, name: 'Você ainda não tem carteira' })).toBeTruthy()
    expect(screen.getByRole('link', { name: 'Criar carteira' }).getAttribute('href')).toBe('/carteiras')
  })
})

describe('botão desabilitado', () => {
  it('muda de cor sem perder contraste', () => {
    render(<LoadMore hasMore loading onLoadMore={vi.fn()} />)
    const { className } = screen.getByRole('button', { name: 'Carregando…' })
    expect(className).not.toContain('opacity')
    // O par está em theme.test.ts.
    expect(className).toContain('disabled:bg-brand-soft disabled:text-muted')
  })
})

describe('LoadMore', () => {
  it('some quando não há mais, e não pede duas vezes enquanto carrega', async () => {
    const onClick = vi.fn()
    const user = userEvent.setup()
    const { container, rerender } = render(<LoadMore hasMore={false} loading={false} onLoadMore={onClick} />)
    expect(container.innerHTML).toBe('')
    rerender(<LoadMore hasMore loading={false} onLoadMore={onClick} />)
    await user.click(screen.getByRole('button', { name: 'Carregar mais' }))
    expect(onClick).toHaveBeenCalledOnce()
    rerender(<LoadMore hasMore loading onLoadMore={onClick} />)
    expect(screen.getByRole<HTMLButtonElement>('button', { name: 'Carregando…' }).disabled).toBe(true)
  })
})

describe('Question', () => {
  function Steps({ onSubmit }: { onSubmit: () => void }) {
    const [step, setStep] = useState(0)
    return (
      <Question
        title={step === 0 ? 'Quanto?' : 'Confirma?'}
        onBack={step === 0 ? undefined : () => setStep(0)}
        onSubmit={() => {
          onSubmit()
          setStep(1)
        }}
      >
        {step === 0 && <input aria-label="Valor" />}
      </Question>
    )
  }

  it('Enter envia sem recarregar e a pergunta nova recebe o foco', async () => {
    const onSubmit = vi.fn()
    const user = userEvent.setup()
    render(<Steps onSubmit={onSubmit} />)
    expect(screen.queryByRole('button', { name: 'Voltar' })).toBeNull()
    await user.type(screen.getByRole('textbox', { name: 'Valor' }), '1{Enter}')
    expect(onSubmit).toHaveBeenCalledOnce()
    expect(document.activeElement).toBe(screen.getByRole('heading', { level: 1, name: 'Confirma?' }))
    await user.click(screen.getByRole('button', { name: 'Voltar' }))
    expect(onSubmit).toHaveBeenCalledOnce()
    expect(screen.getByRole('heading', { level: 1, name: 'Quanto?' })).toBeTruthy()
  })

  it('com uma key por etapa, o campo seguinte abre vazio e a pergunta nova recebe o foco', async () => {
    function Two() {
      const [step, setStep] = useState(0)
      return (
        <Question title={step === 0 ? 'Para quem?' : 'Para quê?'} onSubmit={() => setStep(1)}>
          <TextField key={step} label={step === 0 ? 'Destinatário' : 'Descrição'} />
        </Question>
      )
    }
    const user = userEvent.setup()
    render(<Two />)
    await user.type(screen.getByRole('textbox', { name: 'Destinatário' }), 'nome{Enter}')
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: 'Descrição' }).value).toBe('')
    expect(document.activeElement).toBe(screen.getByRole('heading', { level: 1, name: 'Para quê?' }))
  })

  it('não tira o foco de um campo com autoFocus', () => {
    render(
      <Question title="Quanto?" onSubmit={vi.fn()}>
        {/* eslint-disable-next-line jsx-a11y/no-autofocus */}
        <input aria-label="Valor" autoFocus />
      </Question>,
    )
    expect(document.activeElement).toBe(screen.getByRole('textbox', { name: 'Valor' }))
  })

  it('ocupado, o botão não envia', async () => {
    const onSubmit = vi.fn()
    render(
      <Question title="Quanto?" submitLabel="Transferir" busy onSubmit={onSubmit}>
        x
      </Question>,
    )
    await userEvent.click(screen.getByRole('button', { name: 'Transferir' }))
    expect(onSubmit).not.toHaveBeenCalled()
  })
})
