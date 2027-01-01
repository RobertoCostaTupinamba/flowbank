import { act, fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { describe, expect, it, vi } from 'vitest'
import { ApiProblem } from '../problem'
import { Button, Dialog, MoneyField, ProblemAlert, Skeleton } from './index'

describe('Button', () => {
  it('é do tipo button, alcançado por Tab e acionado por Enter e espaço', async () => {
    const onClick = vi.fn()
    const user = userEvent.setup()
    render(<Button onClick={onClick}>Salvar</Button>)
    const button = screen.getByRole('button', { name: 'Salvar' })
    expect(button.getAttribute('type')).toBe('button')
    await user.tab()
    expect(document.activeElement).toBe(button)
    await user.keyboard('{Enter}')
    await user.keyboard(' ')
    expect(onClick).toHaveBeenCalledTimes(2)
    expect(button.className).toContain('focus-visible:outline')
  })
})

describe('MoneyField', () => {
  function Field({ onCents, error }: { onCents: (cents: number | null) => void; error?: string }) {
    const [value, setValue] = useState('')
    return (
      <MoneyField
        label="Valor"
        value={value}
        error={error}
        onChange={(text, cents) => {
          setValue(text)
          onCents(cents)
        }}
      />
    )
  }

  it('entrega o texto digitado e os centavos', async () => {
    const onCents = vi.fn()
    const user = userEvent.setup()
    render(<Field onCents={onCents} />)
    const input = screen.getByRole<HTMLInputElement>('textbox', { name: 'Valor' })
    await user.tab()
    await user.keyboard('1.234,56')
    expect(input.value).toBe('1.234,56')
    expect(onCents).toHaveBeenLastCalledWith(123456)
    expect(input.getAttribute('inputmode')).toBe('decimal')
  })

  it('mostra erro de preenchimento ao sair com texto inválido', async () => {
    const onCents = vi.fn()
    const user = userEvent.setup()
    render(<Field onCents={onCents} />)
    const input = screen.getByRole('textbox', { name: 'Valor' })
    await user.tab()
    await user.keyboard('1.23')
    expect(input.getAttribute('aria-invalid')).toBe('false')
    await user.tab()
    expect(onCents).toHaveBeenLastCalledWith(null)
    expect(input.getAttribute('aria-invalid')).toBe('true')
    const described = input.getAttribute('aria-describedby') ?? ''
    expect(document.getElementById(described)?.textContent).toContain('1.234,56')
  })

  it('não acusa o campo vazio e mostra o erro recebido', () => {
    render(<Field onCents={vi.fn()} error="Acima do saldo." />)
    const input = screen.getByRole('textbox', { name: 'Valor' })
    expect(input.getAttribute('aria-invalid')).toBe('true')
    expect(screen.getByText('Acima do saldo.')).toBeTruthy()
  })
})

describe('ProblemAlert', () => {
  it('não mostra nada sem erro', () => {
    const { container } = render(<ProblemAlert problem={null} />)
    expect(container.innerHTML).toBe('')
  })

  it('anuncia título, campos e espera', () => {
    const problem = new ApiProblem({
      code: 'rate_limited',
      status: 429,
      title: 'Muitas tentativas.',
      fields: { code: 'Aguarde.' },
      retryAfter: 30,
    })
    render(<ProblemAlert problem={problem} />)
    const alert = screen.getByRole('alert')
    expect(alert.textContent).toContain('Muitas tentativas.')
    expect(alert.textContent).toContain('Aguarde.')
    expect(alert.textContent).toContain('30 s')
  })

  it('não expõe a mensagem de um erro que não veio da API', () => {
    render(<ProblemAlert problem={new TypeError('x is undefined')} />)
    expect(screen.getByRole('alert').textContent).toBe('Algo deu errado. Tente de novo.')
  })
})

describe('Skeleton', () => {
  it('tem nome acessível', () => {
    render(<Skeleton />)
    expect(screen.getByRole('status', { name: 'Carregando' })).toBeTruthy()
  })
})

describe('Dialog', () => {
  it('abre como modal, com nome, e fecha pelo teclado', async () => {
    const onClose = vi.fn()
    const showModal = vi.spyOn(HTMLDialogElement.prototype, 'showModal')
    const user = userEvent.setup()
    render(
      <Dialog open title="Confirmar" onClose={onClose}>
        <p>Tem certeza?</p>
      </Dialog>,
    )
    expect(showModal).toHaveBeenCalledOnce()
    const dialog = screen.getByRole('dialog', { name: 'Confirmar' })
    screen.getByRole('button', { name: 'Fechar' }).focus()
    await user.keyboard('{Enter}')
    expect(onClose).toHaveBeenCalledOnce()
    fireEvent(dialog, new Event('close')) // o navegador emite "close" quando o Esc fecha
    expect(onClose).toHaveBeenCalledTimes(2)
  })

  it('fechado não aparece', () => {
    render(
      <Dialog open={false} title="Confirmar" onClose={vi.fn()}>
        x
      </Dialog>,
    )
    expect(screen.queryByRole('dialog')).toBeNull()
  })
})

describe('MoneyField e leitor de tela', () => {
  it('anuncia o erro e mantém a descrição de quem chama', async () => {
    const user = userEvent.setup()
    render(
      <>
        <p id="saldo">Saldo: R$ 10,00</p>
        <MoneyField label="Valor" value="1.23" onChange={vi.fn()} aria-describedby="saldo" />
      </>,
    )
    const input = screen.getByRole('textbox', { name: 'Valor' })
    expect(input.getAttribute('aria-describedby')).toBe('saldo')
    await user.tab()
    await user.tab()
    const error = screen.getByRole('alert')
    expect(input.getAttribute('aria-describedby')).toBe(`saldo ${error.id}`)
  })
})

describe('Dialog que a tela não quer fechar', () => {
  const view = (open: boolean, onClose: () => void) => (
    <Dialog open={open} title="Confirmar" onClose={onClose}>
      x
    </Dialog>
  )

  it('Esc não fecha sozinho: quem decide é a tela', () => {
    const onClose = vi.fn()
    render(view(true, onClose))
    const dialog = screen.getByRole<HTMLDialogElement>('dialog')
    const esc = new Event('cancel', { cancelable: true })
    fireEvent(dialog, esc)
    expect(esc.defaultPrevented).toBe(true)
    expect(onClose).toHaveBeenCalledOnce()
    expect(dialog.open).toBe(true)
  })

  it('no segundo Esc, que o navegador não deixa impedir, chama onClose uma vez só', () => {
    const onClose = vi.fn()
    render(view(true, onClose))
    const dialog = screen.getByRole<HTMLDialogElement>('dialog')
    act(() => {
      fireEvent(dialog, new Event('cancel', { cancelable: false }))
      dialog.open = false
      dialog.dispatchEvent(new Event('close'))
    })
    expect(onClose).toHaveBeenCalledOnce()
    expect(dialog.open).toBe(true)
  })

  it('reabre se o navegador fechar mesmo assim e a tela mantiver aberto', () => {
    render(view(true, vi.fn()))
    const dialog = screen.getByRole<HTMLDialogElement>('dialog')
    act(() => {
      dialog.open = false
      dialog.dispatchEvent(new Event('close'))
    })
    expect(dialog.open).toBe(true)
  })
})
