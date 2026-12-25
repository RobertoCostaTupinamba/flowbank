import { act, fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiProblem, type ProblemCode } from '../problem'
import { StepUpDialog } from './index'

afterEach(() => {
  vi.useRealTimers()
})

const problem = (code: ProblemCode, status: number, title: string, retryAfter?: number) =>
  new ApiProblem({ code, status, title, retryAfter })

function setup(onSubmit: (code: string) => Promise<unknown> = () => Promise.resolve()) {
  const props = {
    onSubmit: vi.fn(onSubmit),
    onSuccess: vi.fn(),
    onCancel: vi.fn(),
    onUnauthenticated: vi.fn(),
  }
  const view = render(<StepUpDialog open {...props} />)
  const input = screen.getByRole<HTMLInputElement>('textbox', { name: 'Código de 6 dígitos' })
  return { ...props, ...view, input }
}
const type = (input: HTMLElement, value: string) => fireEvent.change(input, { target: { value } })
const submit = async (input: HTMLInputElement) => {
  await act(async () => {
    fireEvent.submit(input.form!)
  })
}
const confirm = () => screen.getByRole<HTMLButtonElement>('button', { name: 'Confirmar' })
const cancel = () => screen.getByRole<HTMLButtonElement>('button', { name: 'Cancelar' })

describe('StepUpDialog', () => {
  it('tem nome e campo próprio para código, aceita colar com espaço', async () => {
    const { input, onSubmit, onSuccess } = setup()
    expect(screen.getByRole('dialog', { name: 'Confirme sua identidade' })).toBeTruthy()
    expect(input.getAttribute('inputmode')).toBe('numeric')
    expect(input.getAttribute('autocomplete')).toBe('one-time-code')
    expect(input.hasAttribute('name')).toBe(false)
    const user = userEvent.setup()
    await user.click(input)
    await user.paste(' 123 456 ')
    expect(input.value).toBe('123456')
    await user.keyboard('{Enter}')
    expect(onSubmit).toHaveBeenCalledWith('123456')
    expect(onSuccess).toHaveBeenCalledOnce()
    expect(input.value).toBe('')
  })

  it('não envia menos de seis dígitos', async () => {
    const { input, onSubmit } = setup()
    type(input, '12345')
    await submit(input)
    expect(confirm().disabled).toBe(true)
    expect(onSubmit).not.toHaveBeenCalled()
  })

  it('envia um por vez e não fecha durante o envio', async () => {
    let finish!: () => void
    const { input, onSubmit, onCancel } = setup(() => new Promise<void>((done) => (finish = done)))
    type(input, '123456')
    await submit(input)
    await submit(input)
    expect(onSubmit).toHaveBeenCalledOnce()
    expect(confirm().disabled).toBe(true)
    expect(cancel().disabled).toBe(true)
    fireEvent(screen.getByRole('dialog'), new Event('cancel', { cancelable: true }))
    expect(onCancel).not.toHaveBeenCalled()
    await act(async () => finish())
    expect(cancel().disabled).toBe(false)
  })

  it('invalid_code mostra a mensagem do servidor, limpa e foca o campo', async () => {
    const { input, onSuccess } = setup(() => Promise.reject(problem('invalid_code', 401, 'Código inválido.')))
    type(input, '123456')
    confirm().focus()
    await submit(input)
    expect(screen.getByRole('alert').textContent).toBe('Código inválido.')
    expect(input.value).toBe('')
    expect(document.activeElement).toBe(input)
    expect(input.getAttribute('aria-invalid')).toBe('true')
    expect(input.getAttribute('aria-describedby')).toBe(screen.getByRole('alert').id)
    expect(screen.getByRole('dialog')).toBeTruthy()
    expect(onSuccess).not.toHaveBeenCalled()
  })

  it('429 segura o envio pelo Retry-After e não reenvia sozinho', async () => {
    vi.useFakeTimers()
    const { input, onSubmit } = setup(() => Promise.reject(problem('rate_limited', 429, 'Muitas tentativas.', 2)))
    type(input, '123456')
    await submit(input)
    expect(screen.getByRole('dialog').textContent).toContain('Espere 2 s')
    expect(input.getAttribute('aria-invalid')).toBe('false')
    expect(input.getAttribute('aria-describedby')).toBe(screen.getByRole('alert').id)
    type(input, '654321')
    expect(confirm().disabled).toBe(true)
    await submit(input)
    await act(() => vi.advanceTimersByTimeAsync(1000))
    expect(screen.getByRole('dialog').textContent).toContain('Espere 1 s')
    await act(() => vi.advanceTimersByTimeAsync(5000))
    expect(screen.getByRole('dialog').textContent).not.toContain('Espere')
    expect(confirm().disabled).toBe(false)
    expect(onSubmit).toHaveBeenCalledOnce()
  })

  it.each([
    ['no_response', problem('no_response', 0, 'Sem resposta.')],
    ['5xx', problem('temporarily_unavailable', 503, 'Indisponível.')],
    ['erro qualquer', new TypeError('terminated')],
  ])('resultado desconhecido (%s) é dito e não é reenviado', async (_name, error) => {
    const { input, onSubmit, onSuccess } = setup(() => Promise.reject(error))
    type(input, '123456')
    await submit(input)
    expect(screen.getByRole('alert').textContent).toContain('Não sabemos se o código foi confirmado')
    expect(input.getAttribute('aria-invalid')).toBe('false')
    expect(input.getAttribute('aria-describedby')).toBe(screen.getByRole('alert').id)
    expect(input.value).toBe('')
    expect(onSubmit).toHaveBeenCalledOnce()
    expect(onSuccess).not.toHaveBeenCalled()
    type(input, '654321')
    expect(confirm().disabled).toBe(false)
  })

  it('unauthenticated volta para quem chamou', async () => {
    const error = problem('unauthenticated', 401, 'Entre de novo.')
    const { input, onUnauthenticated, onCancel } = setup(() => Promise.reject(error))
    type(input, '123456')
    await submit(input)
    expect(onUnauthenticated).toHaveBeenCalledWith(error)
    expect(onCancel).not.toHaveBeenCalled()
  })

  it('Cancelar e Esc avisam quem chamou; o código não vai para log, endereço nem localStorage', async () => {
    const logs = (['log', 'info', 'warn', 'error', 'debug'] as const).map((m) => vi.spyOn(console, m))
    const stored = vi.spyOn(Storage.prototype, 'setItem')
    const { input, onCancel } = setup(() => Promise.reject(problem('invalid_code', 401, 'x')))
    type(input, '987654')
    await submit(input)
    type(input, '987654')
    fireEvent.click(cancel())
    fireEvent(screen.getByRole('dialog'), new Event('cancel', { cancelable: true }))
    expect(onCancel).toHaveBeenCalledTimes(2)
    expect(input.value).toBe('')
    expect(screen.queryByRole('alert')).toBeNull()
    expect(window.location.href).not.toContain('987654')
    expect(stored).not.toHaveBeenCalled()
    logs.forEach((log) => expect(log).not.toHaveBeenCalled())
  })
})

describe('StepUpDialog dentro do formulário de uma operação', () => {
  it.each([
    ['clique', (user: ReturnType<typeof userEvent.setup>) => user.click(confirm())],
    ['Enter', (user: ReturnType<typeof userEvent.setup>) => user.keyboard('{Enter}')],
  ])('confirmar com %s não envia o formulário de fora', async (_name, act_) => {
    const consoleError = vi.spyOn(console, 'error')
    const outer = vi.fn((event: { preventDefault: () => void }) => event.preventDefault())
    const onSubmit = vi.fn(() => Promise.resolve())
    render(
      <form onSubmit={outer}>
        <StepUpDialog open onSubmit={onSubmit} onSuccess={vi.fn()} onCancel={vi.fn()} onUnauthenticated={vi.fn()} />
      </form>,
    )
    // O jsdom envia o <form> aninhado; o navegador recarrega a página. Só o HTML mostra a diferença.
    expect(document.querySelector('form form')).toBeNull()
    const user = userEvent.setup()
    await user.type(screen.getByRole('textbox', { name: 'Código de 6 dígitos' }), '123456')
    await act_(user)
    expect(onSubmit).toHaveBeenCalledOnce()
    expect(outer).not.toHaveBeenCalled()
    expect(consoleError).not.toHaveBeenCalled()
  })
})
