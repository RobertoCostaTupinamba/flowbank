import { QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent, { type UserEvent } from '@testing-library/user-event'
import { http, HttpResponse } from 'msw'
import { setupServer } from 'msw/node'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import { handlers } from '../../mocks/handlers'
import { createQueryClient } from '../../queryClient'
import { routes } from '../../routes'

// O diálogo do código, nas telas que o desenham: com a sessão sendo conferida, ele some junto com elas.
const server = setupServer(...handlers)
const requests: string[] = []
beforeAll(() => {
  server.listen({ onUnhandledFrame: 'error' })
  server.events.on('request:start', ({ request }) => void requests.push(`${request.method} ${new URL(request.url).pathname}`))
})
afterEach(() => {
  server.resetHandlers()
  requests.length = 0
  vi.unstubAllGlobals()
  vi.unstubAllEnvs()
})
afterAll(() => server.close())

const needsCode = () => HttpResponse.json({ title: 'Confirme.', status: 403, code: 'step_up_required' }, { status: 403 })

const screens = [
  {
    name: 'na ficha',
    path: '/clientes/019b5170-0a00-7000-8000-000000000001',
    async ask(user: UserEvent) {
      await user.click(await screen.findByRole('button', { name: 'Bloquear Principal' }))
      const dialog = screen.getByRole('dialog')
      await user.type(within(dialog).getByLabelText('Motivo'), 'Conta invadida.')
      const send = within(dialog).getByRole('button', { name: 'Bloquear' })
      await user.click(send)
      return send
    },
  },
  {
    name: 'na fila',
    path: '/atos',
    async ask(user: UserEvent) {
      await user.click(await screen.findByRole('button', { name: 'Confirmar' }))
      const send = within(screen.getByRole('dialog')).getByRole('button', { name: 'Confirmar' })
      await user.click(send)
      return send
    },
  },
]

const codeDialog = () => screen.queryByRole('dialog', { name: 'Confirme sua identidade' })

// Até o diálogo do código aberto, com os seis dígitos já digitados.
async function askCode({ path, ask }: (typeof screens)[number]) {
  server.use(http.post('*/v1/actions', needsCode), http.post('*/v1/actions/:actionId/confirm', needsCode))
  render(
    <QueryClientProvider client={createQueryClient()}>
      <RouterProvider router={createMemoryRouter(routes, { initialEntries: [path] })} />
    </QueryClientProvider>,
  )
  const user = userEvent.setup()
  const sender = await ask(user)
  const dialog = await screen.findByRole<HTMLDialogElement>('dialog', { name: 'Confirme sua identidade' })
  const field = within(dialog).getByLabelText<HTMLInputElement>('Código de 6 dígitos')
  await user.type(field, '123456')
  requests.length = 0
  return { dialog, field, sender, user }
}

// Segura o GET /me: é a conferência de quem volta à aba, onde outro administrador pode ter entrado.
async function comeBack(id: string) {
  let release!: () => void
  const held = new Promise<void>((resolve) => (release = resolve))
  server.use(
    http.get('*/v1/me', async () => {
      await held
      return HttpResponse.json({ id, email: 'admin@exemplo.test', display_name: 'Admin' })
    }),
  )
  await act(async () => void window.dispatchEvent(new Event('focus')))
  return () => act(async () => release())
}

describe.each(screens)('diálogo do código $name', (where) => {
  it('some enquanto a sessão é conferida e volta aberto', async () => {
    const { dialog, field } = await askCode(where)
    const release = await comeBack('019b5170-0a00-7000-8000-000000000001')
    await waitFor(() => expect(field.closest('[hidden]')).not.toBeNull())
    await release()
    await waitFor(() => expect(field.closest('[hidden]')).toBeNull())
    expect(dialog.open).toBe(true)
    expect(field.value).toBe('123456')
  })

  // O jsdom não tira o foco de um botão desabilitado, como o navegador faz: estes dois provam que o foco é
  // devolvido a quem enviou, e não a perda em si.
  it('cancelar o código devolve o foco a quem enviou', async () => {
    const { dialog, sender, user } = await askCode(where)
    await user.click(within(dialog).getByRole('button', { name: 'Cancelar' }))
    await waitFor(() => expect(document.activeElement).toBe(sender))
  })

  it('código aceito e ato recusado: o foco volta a quem enviou', async () => {
    const { dialog, sender, user } = await askCode(where)
    const refuse = () => HttpResponse.json({ title: 'Já existe.', status: 409, code: 'action_exists' }, { status: 409 })
    server.use(http.post('*/v1/actions', refuse), http.post('*/v1/actions/:actionId/confirm', refuse))
    await user.click(within(dialog).getByRole('button', { name: 'Confirmar' }))
    await screen.findByText('Já existe.')
    await waitFor(() => expect(document.activeElement).toBe(sender))
  })

  it('com outra pessoa na sessão, não reaparece e nada sai sozinho', async () => {
    vi.stubEnv('BASE_URL', '/admin/')
    const replace = vi.fn()
    const { field } = await askCode(where)
    vi.stubGlobal('location', { ...window.location, origin: window.location.origin, replace })
    const release = await comeBack('019b5170-0a00-7000-8000-000000000099')
    await release()
    await waitFor(() => expect(replace).toHaveBeenCalledExactlyOnceWith('/admin/'))
    expect(field.closest('[hidden]')).not.toBeNull()
    expect(codeDialog()).toBeNull()
    expect(requests).toEqual(['GET /v1/me'])
  })
})
