import { Button, ProblemAlert, TextField } from '@flowbank/shared/components'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { setupServer } from 'msw/node'
import { useState } from 'react'
import { afterAll, afterEach, beforeAll, expect, it } from 'vitest'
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
    send: async () => (await api.POST('/actions', { body: { kind: 'freeze_wallet', wallet_id, reason } })).data!,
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

async function send() {
  render(<Screen />)
  const user = userEvent.setup()
  await user.type(screen.getByLabelText('Motivo'), 'Conta invadida.')
  await user.click(screen.getByRole('button', { name: 'Enviar' }))
  return user
}

it('com código recente, envia uma vez só e entrega o que voltou', async () => {
  await send()
  expect(await screen.findByText('Feito: pending')).toBeTruthy()
  expect(requests).toEqual(['POST /v1/actions'])
})
