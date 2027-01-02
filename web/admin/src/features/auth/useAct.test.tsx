import { Button, Dialog, ProblemAlert, TextField } from '@flowbank/shared/components'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { http, HttpResponse } from 'msw'
import { setupServer } from 'msw/node'
import { StrictMode, useState } from 'react'
import { afterAll, afterEach, beforeAll, expect, it, vi } from 'vitest'
import { api } from '../../api'
import { handlers } from '../../mocks/handlers'
import { useAct } from './useAct'

const server = setupServer(...handlers)
const requests: string[] = []
beforeAll(() => {
  server.listen({ onUnhandledFrame: 'error' })
  server.events.on('request:start', ({ request }) => void requests.push(`${request.method} ${new URL(request.url).pathname}`))
})
afterEach(() => {
  server.resetHandlers()
  requests.length = 0
})
afterAll(() => server.close())

const wallet_id = '019b5170-0a00-7000-8000-00000000000a'

// A menor tela que usa a peça: um campo, um botão, o erro e o que voltou.
function Screen() {
  const [reason, setReason] = useState('')
  const [done, setDone] = useState('')
  const act = useAct({
    send: async () => (await api.POST('/actions', { body: { kind: 'unfreeze_wallet', wallet_id, reason } })).data!,
    onSuccess: (data) => setDone(`Feito: ${data.status}`),
  })
  return (
    <>
      <TextField label="Motivo" value={reason} onChange={(event) => setReason(event.target.value)} />
      <Button disabled={act.busy} onClick={act.run}>
        Enviar
      </Button>
      <ProblemAlert problem={act.error} />
      <p>{done}</p>
      {act.dialog}
    </>
  )
}

async function send(ui = <Screen />) {
  render(ui)
  const user = userEvent.setup()
  await user.type(screen.getByLabelText('Motivo'), 'Conta invadida.')
  await user.click(screen.getByRole('button', { name: 'Enviar' }))
  return user
}

const problem = (path: string, status: number, code: string, options?: { once: boolean }) =>
  http.post(`*/v1${path}`, () => HttpResponse.json({ title: `Mensagem de ${code}.`, status, code }, { status }), options)
const needsCode = (options?: { once: boolean }) => problem('/actions', 403, 'step_up_required', options)

const codeField = () => screen.getByLabelText<HTMLInputElement>('Código de 6 dígitos')
const codeDialog = () => codeField().closest('dialog')!
const asked = () => waitFor(() => expect(codeDialog().open).toBe(true))
async function confirmCode(user: Awaited<ReturnType<typeof send>>) {
  await asked()
  await user.type(codeField(), '123456')
  await user.click(screen.getByRole('button', { name: 'Confirmar' }))
}
// Um instante para um reenvio indevido aparecer.
const settle = () => act(() => new Promise((resolve) => setTimeout(resolve, 50)))

it('com código recente, envia uma vez só e entrega o que voltou', async () => {
  await send()
  expect(await screen.findByText('Feito: pending')).toBeTruthy()
  expect(requests).toEqual(['POST /v1/actions'])
})

it('sem código recente, pede o código e envia de novo', async () => {
  server.use(needsCode({ once: true }))
  // StrictMode monta, desmonta e monta de novo: o reenvio não pode achar que a tela saiu.
  const user = await send(
    <StrictMode>
      <Screen />
    </StrictMode>,
  )
  await confirmCode(user)
  expect(await screen.findByText('Feito: pending')).toBeTruthy()
  expect(requests).toEqual(['POST /v1/actions', 'POST /v1/sessions/current/step-up', 'POST /v1/actions'])
  expect(codeDialog().open).toBe(false)
  expect(screen.queryByRole('alert')).toBeNull()
})

it('cancelar o código mantém o que foi digitado, sem reenvio nem erro', async () => {
  server.use(needsCode())
  const user = await send()
  await asked()
  await user.click(screen.getByRole('button', { name: 'Cancelar' }))
  await settle()
  expect(codeDialog().open).toBe(false)
  expect(screen.getByLabelText<HTMLInputElement>('Motivo').value).toBe('Conta invadida.')
  expect(screen.queryByRole('alert')).toBeNull()
  expect(requests).toEqual(['POST /v1/actions'])
})

it('código errado mantém o diálogo e não reenvia', async () => {
  server.use(needsCode(), problem('/sessions/current/step-up', 401, 'invalid_code'))
  const user = await send()
  await confirmCode(user)
  expect((await screen.findByRole('alert')).textContent).toBe('Mensagem de invalid_code.')
  await settle()
  expect(codeDialog().open).toBe(true)
  expect(requests).toEqual(['POST /v1/actions', 'POST /v1/sessions/current/step-up'])
})

it('sessão encerrada ao confirmar o código fecha o diálogo e não reenvia', async () => {
  server.use(needsCode(), problem('/sessions/current/step-up', 401, 'unauthenticated'))
  const user = await send()
  await confirmCode(user)
  await waitFor(() => expect(codeDialog().open).toBe(false))
  await settle()
  expect(screen.getByLabelText<HTMLInputElement>('Motivo').value).toBe('Conta invadida.')
  expect(screen.queryByRole('alert')).toBeNull()
  expect(requests).toEqual(['POST /v1/actions', 'POST /v1/sessions/current/step-up'])
})

it('se a tela sai antes de o código ser aceito, não reenvia', async () => {
  let release!: () => void
  const gate = new Promise<void>((resolve) => (release = resolve))
  server.use(
    needsCode(),
    http.post('*/v1/sessions/current/step-up', async () => {
      await gate
      return HttpResponse.json({ stage: 'full' })
    }),
  )
  const user = await send()
  await confirmCode(user)
  await waitFor(() => expect(requests).toHaveLength(2))
  cleanup()
  release()
  await settle()
  expect(requests).toEqual(['POST /v1/actions', 'POST /v1/sessions/current/step-up'])
})

it('erro que não é de código aparece na tela e não abre diálogo', async () => {
  server.use(problem('/actions', 409, 'action_exists'))
  await send()
  expect((await screen.findByRole('alert')).textContent).toContain('Mensagem de action_exists.')
  expect(codeDialog().open).toBe(false)
  expect(requests).toEqual(['POST /v1/actions'])
})

it('se o servidor ainda pede o código depois da confirmação, pergunta de novo sem reenviar sozinho', async () => {
  server.use(needsCode())
  const user = await send()
  await confirmCode(user)
  await waitFor(() => expect(requests).toHaveLength(3))
  await settle()
  await asked()
  expect(screen.queryByRole('alert')).toBeNull()
  expect(requests).toEqual(['POST /v1/actions', 'POST /v1/sessions/current/step-up', 'POST /v1/actions'])
})

it('fechar o diálogo do código não fecha o diálogo de quem usa', async () => {
  server.use(needsCode())
  const close = vi.fn()
  await send(
    <Dialog open title="Ato" onClose={close}>
      <Screen />
    </Dialog>,
  )
  await asked()
  // O jsdom não dispara estes eventos sozinho.
  const dialog = codeDialog()
  fireEvent(dialog, new Event('cancel', { cancelable: true }))
  fireEvent(dialog, new Event('close'))
  expect(close).not.toHaveBeenCalled()
})
