import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { http, HttpResponse } from 'msw'
import { setupServer } from 'msw/node'
import { StrictMode } from 'react'
import { MemoryRouter } from 'react-router'
import { afterAll, afterEach, beforeAll, expect, it, vi } from 'vitest'
import type { components } from '../../schema'
import { WalletActions } from './WalletActions'

type S = components['schemas']

const server = setupServer()
const bodies: unknown[] = []
beforeAll(() => server.listen({ onUnhandledFrame: 'error' }))
afterEach(() => {
  server.resetHandlers()
  bodies.length = 0
})
afterAll(() => server.close())

const wallet_id = '019b5170-0a00-7000-8000-00000000000a'
const active: S['AdminWallet'] = { id: wallet_id, name: 'Viagem', balance_cents: 123456, frozen_at: null }
const frozen: S['AdminWallet'] = { ...active, frozen_at: '2026-12-22T15:30:00Z' }
const reason = 'Conta invadida.'

const respond = (next: () => Response | Promise<Response>) =>
  server.use(
    http.post('*/v1/actions', async ({ request }) => {
      bodies.push(await request.json())
      return next()
    }),
  )
const accepted = (status: 'applied' | 'pending') => () => HttpResponse.json({ status }, { status: 201 })

function mount(wallet = active) {
  const onChanged = vi.fn()
  // StrictMode monta, desmonta e monta de novo: a resposta não pode achar que a tela saiu.
  const ui = (current: S['AdminWallet']) => (
    <StrictMode>
      <MemoryRouter>
        <WalletActions wallet={current} onChanged={onChanged} dialogs={document.body} />
      </MemoryRouter>
    </StrictMode>
  )
  const view = render(ui(wallet))
  return { onChanged, rerender: (next: S['AdminWallet']) => view.rerender(ui(next)), unmount: view.unmount, user: userEvent.setup() }
}

const field = () => screen.getByLabelText<HTMLInputElement>('Motivo')
const dialog = () => field().closest('dialog')!
const submit = (name: string) => within(dialog()).getByRole<HTMLButtonElement>('button', { name })

it('K1: bloquear exige o motivo, envia o pedido e avisa a página uma vez', async () => {
  respond(accepted('applied'))
  const { user, onChanged } = mount()
  await user.click(screen.getByRole('button', { name: 'Bloquear Viagem' }))
  expect(dialog().open).toBe(true)
  expect(dialog().textContent).toContain(
    'O cliente deixa de enviar dinheiro desta carteira na hora. Ela continua recebendo. Ele não vê o motivo.',
  )
  expect(field().required).toBe(true)
  expect(field().maxLength).toBe(500)
  expect(submit('Bloquear').disabled).toBe(true)
  await user.type(field(), '   {Enter}')
  expect(submit('Bloquear').disabled).toBe(true)
  expect(bodies).toEqual([])

  await user.clear(field())
  await user.type(field(), reason)
  await user.click(submit('Bloquear'))
  await waitFor(() => expect(dialog().open).toBe(false))
  expect(bodies).toEqual([{ kind: 'freeze_wallet', wallet_id, reason }])
  expect(onChanged).toHaveBeenCalledTimes(1)
})

const requestedText = 'Pedido enviado. Outro administrador precisa confirmar em até 24 horas.'

async function fill(user: ReturnType<typeof userEvent.setup>, button: string) {
  await user.click(screen.getByRole('button', { name: `${button} Viagem` }))
  await user.type(field(), reason)
  await user.click(submit(button))
}

it('K2: pedir desbloqueio mostra o aviso com o link para os atos, só enquanto bloqueada', async () => {
  respond(accepted('pending'))
  const { user, onChanged, rerender } = mount(frozen)
  expect(screen.queryByRole('button', { name: /^Bloquear/ })).toBeNull()
  const status = screen.getByRole('status')
  expect(status.textContent).toBe('')
  await user.click(screen.getByRole('button', { name: 'Pedir desbloqueio Viagem' }))
  expect(dialog().textContent).toContain('Outro administrador precisa confirmar em até 24 horas.')
  await user.type(field(), reason)
  await user.click(submit('Pedir desbloqueio'))
  await waitFor(() => expect(dialog().open).toBe(false))
  expect(bodies).toEqual([{ kind: 'unfreeze_wallet', wallet_id, reason }])
  // A mesma região de antes: a que entra na tela já com o texto não é anunciada por todo leitor de tela.
  expect(screen.getByRole('status')).toBe(status)
  expect(status.textContent).toBe(`${requestedText} Atos`)
  expect(screen.getByRole('link', { name: 'Atos' }).getAttribute('href')).toBe('/atos')
  expect(onChanged).not.toHaveBeenCalled()

  rerender(active)
  expect(status.textContent).toBe('')
  // Bloqueada de novo é outro bloqueio: o pedido antigo não vale para ele.
  rerender({ ...active, frozen_at: '2026-12-30T10:00:00Z' })
  expect(status.textContent).toBe('')
})

it('K2: 409 action_exists aparece no diálogo, que continua aberto', async () => {
  const title = 'Já existe um pedido em aberto deste tipo para o mesmo alvo.'
  respond(() => HttpResponse.json({ title, status: 409, code: 'action_exists' }, { status: 409 }))
  const { user, onChanged } = mount(frozen)
  await fill(user, 'Pedir desbloqueio')
  expect((await within(dialog()).findByRole('alert')).textContent).toContain(title)
  expect(dialog().open).toBe(true)
  expect(field().value).toBe(reason)
  expect(screen.getByRole('status').textContent).toBe('')
  expect(onChanged).not.toHaveBeenCalled()
})

const codeDialog = () => screen.getByLabelText('Código de 6 dígitos').closest('dialog')!

it('K3: cancelar o código mantém o motivo digitado, sem erro nem reenvio', async () => {
  respond(() => HttpResponse.json({ title: 'Confirme o código.', status: 403, code: 'step_up_required' }, { status: 403 }))
  const { user, onChanged } = mount()
  await fill(user, 'Bloquear')
  await waitFor(() => expect(codeDialog().open).toBe(true))
  await user.click(within(codeDialog()).getByRole('button', { name: 'Cancelar' }))
  expect(codeDialog().open).toBe(false)
  expect(dialog().open).toBe(true)
  expect(field().value).toBe(reason)
  expect(within(dialog()).queryByRole('alert')).toBeNull()
  expect(bodies).toHaveLength(1)
  expect(onChanged).not.toHaveBeenCalled()
})

it.each([
  [
    '503',
    () => HttpResponse.json({ title: 'Tente mais tarde.', status: 503, code: 'temporarily_unavailable' }, { status: 503 }),
    'Tente mais tarde.',
  ],
  ['sem resposta', () => HttpResponse.error(), 'Sem resposta do servidor.'],
])('K4: resultado desconhecido (%s) atualiza a página e o novo envio é o mesmo bloqueio', async (_, failure, message) => {
  respond(failure)
  const { user, onChanged, rerender } = mount()
  await fill(user, 'Bloquear')
  expect((await within(dialog()).findByRole('alert')).textContent).toContain(message)
  expect(onChanged).toHaveBeenCalledTimes(1)
  expect(dialog().open).toBe(true)
  expect(field().value).toBe(reason)

  // O bloqueio tinha sido aplicado: a página volta com a carteira bloqueada.
  rerender(frozen)
  expect(dialog().textContent).toContain('Bloquear carteira')
  expect(dialog().textContent).toContain('O cliente deixa de enviar dinheiro desta carteira na hora.')
  respond(accepted('applied'))
  await user.click(submit('Bloquear'))
  await waitFor(() => expect(dialog().open).toBe(false))
  const sent = { kind: 'freeze_wallet', wallet_id, reason }
  expect(bodies).toEqual([sent, sent])
  expect(onChanged).toHaveBeenCalledTimes(2)
})

it('enquanto envia, o diálogo não fecha (botão nem Esc) e não envia duas vezes', async () => {
  let release!: () => void
  const gate = new Promise<void>((resolve) => (release = resolve))
  respond(async () => {
    await gate
    return accepted('applied')()
  })
  const { user, onChanged } = mount()
  await fill(user, 'Bloquear')
  await waitFor(() => expect(bodies).toHaveLength(1))
  expect(submit('Bloquear').disabled).toBe(true)
  expect(submit('Fechar').disabled).toBe(true)
  expect(field().readOnly).toBe(true)
  // O jsdom não dispara o Esc sozinho.
  fireEvent(dialog(), new Event('cancel', { cancelable: true }))
  fireEvent.submit(field().closest('form')!)
  expect(dialog().open).toBe(true)
  release()
  await waitFor(() => expect(dialog().open).toBe(false))
  expect(bodies).toHaveLength(1)
  expect(onChanged).toHaveBeenCalledTimes(1)
})

it('abrir de novo começa limpo: sem o motivo nem o erro de antes', async () => {
  respond(() => HttpResponse.json({ title: 'Não foi possível.', status: 409, code: 'action_exists' }, { status: 409 }))
  const { user } = mount()
  await fill(user, 'Bloquear')
  await within(dialog()).findByRole('alert')
  await user.click(submit('Fechar'))
  await user.click(screen.getByRole('button', { name: 'Bloquear Viagem' }))
  expect(field().value).toBe('')
  expect(within(dialog()).queryByRole('alert')).toBeNull()
})

it('422 no motivo aparece também no campo', async () => {
  const message = 'Escreva um motivo de 1 a 500 caracteres.'
  respond(() =>
    HttpResponse.json(
      { title: 'Confira os campos.', status: 422, code: 'validation_failed', fields: { reason: message } },
      { status: 422 },
    ),
  )
  const { user } = mount()
  await fill(user, 'Bloquear')
  await waitFor(() => expect(field().getAttribute('aria-invalid')).toBe('true'))
  expect(document.getElementById(field().getAttribute('aria-describedby')!)!.textContent).toBe(message)
})

it.each([
  ['aceito', accepted('applied')],
  ['sem resposta', () => HttpResponse.error()],
])('resposta que chega depois de a tela sair (%s) não consulta o cliente', async (_, late) => {
  let release!: () => void
  const gate = new Promise<void>((resolve) => (release = resolve))
  let answered = false
  respond(async () => {
    await gate
    answered = true
    return late()
  })
  const { user, onChanged, unmount } = mount()
  await fill(user, 'Bloquear')
  await waitFor(() => expect(bodies).toHaveLength(1))
  unmount()
  release()
  await waitFor(() => expect(answered).toBe(true))
  // Um instante para a resposta chegar a quem pediu.
  await act(() => new Promise((resolve) => setTimeout(resolve, 50)))
  expect(onChanged).not.toHaveBeenCalled()
})
