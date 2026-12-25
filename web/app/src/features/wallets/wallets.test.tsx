import { screen, waitFor } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { expect, it, vi } from 'vitest'
import { open, problem, setup } from '../auth/testing'
import { wallet } from './mocks'

const server = setup()

it('lista as carteiras com saldo e link', async () => {
  open('/carteiras')
  const link = await screen.findByRole('link', { name: /Principal/ })
  expect(link.getAttribute('href')).toBe(`/carteiras/${wallet.id}`)
  expect(link.textContent).toContain('1.234,56')
})

it('cria uma carteira e limpa o campo', async () => {
  const bodies: unknown[] = []
  let items: (typeof wallet)[] = []
  server.use(
    http.get('*/v1/wallets', () => HttpResponse.json({ items })),
    http.post('*/v1/wallets', async ({ request }) => {
      bodies.push(await request.json())
      items = [{ ...wallet, name: 'Viagem' }]
      return HttpResponse.json(items[0], { status: 201 })
    }),
  )
  const { user } = open('/carteiras')
  await screen.findByText('Você ainda não tem carteira.')
  await user.type(screen.getByLabelText('Nome da nova carteira'), 'Viagem')
  await user.click(screen.getByRole('button', { name: 'Criar carteira' }))
  await screen.findByRole('link', { name: /Viagem/ })
  expect(bodies).toEqual([{ name: 'Viagem' }])
  expect((screen.getByLabelText('Nome da nova carteira') as HTMLInputElement).value).toBe('')
})

it.each([
  [422, 'validation_failed'],
  [400, 'invalid_request'],
  [403, 'cross_origin'],
  [500, 'internal_error'],
])('criar com %i %s mostra a mensagem', async (status, code) => {
  server.use(problem('post', '/wallets', status, code))
  const { user } = open('/carteiras')
  await user.click(await screen.findByRole('button', { name: 'Criar carteira' }))
  expect((await screen.findByRole('alert')).textContent).toContain(`Mensagem de ${code}.`)
})

it('copia o código da carteira', async () => {
  const { user } = open(`/carteiras/${wallet.id}`)
  // userEvent.setup() instala uma área de transferência de mentira.
  await user.click(await screen.findByRole('button', { name: 'Copiar código' }))
  await screen.findByText('Código copiado.')
  expect(await navigator.clipboard.readText()).toBe(wallet.id)
})

it('sem área de transferência, manda selecionar o código', async () => {
  const { user } = open(`/carteiras/${wallet.id}`)
  const button = await screen.findByRole('button', { name: 'Copiar código' })
  vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(new Error())
  await user.click(button)
  await screen.findByText(/selecione o código/)
  const field = screen.getByLabelText<HTMLInputElement>('Código da carteira')
  expect(field.readOnly).toBe(true)
  await user.tab({ shift: true })
  expect(document.activeElement).toBe(field)
  expect(field.value.slice(field.selectionStart!, field.selectionEnd!)).toBe(wallet.id)
})

it('carteira bloqueada diz que recebe, mas não envia', async () => {
  server.use(http.get('*/v1/wallets/:id', () => HttpResponse.json({ ...wallet, frozen: true })))
  open(`/carteiras/${wallet.id}`)
  await waitFor(() => expect(screen.getByText(/recebe, mas não envia/)).toBeTruthy())
})

it.each([
  [404, 'not_found'],
  [400, 'invalid_request'],
  [503, 'temporarily_unavailable'],
])('carteira com %i %s mostra a mensagem e a saída', async (status, code) => {
  server.use(problem('get', '/wallets/:id', status, code))
  open(`/carteiras/${wallet.id}`)
  expect((await screen.findByRole('alert')).textContent).toContain(`Mensagem de ${code}.`)
  expect(screen.getByRole('link', { name: 'Ver minhas carteiras' })).toBeTruthy()
})
