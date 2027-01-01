import { screen, waitFor } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { expect, it } from 'vitest'
import { me } from './mocks'
import { open, problem, setup } from './testing'

const server = setup()

async function register() {
  const app = open('/cadastro')
  await app.user.type(screen.getByLabelText('E-mail'), 'ana@exemplo.test')
  await app.user.type(screen.getByLabelText('Seu nome'), 'Ana Fictícia')
  await app.user.type(screen.getByLabelText('Senha'), 'uma senha comprida')
  await app.user.click(screen.getByRole('button', { name: 'Criar conta' }))
  return app
}

it('cadastra, abre o início e grava o usuário', async () => {
  let body: unknown
  server.use(
    http.post('*/v1/users', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json(me, { status: 201 })
    }),
  )
  await register()
  await screen.findByRole('heading', { level: 1, name: 'Visão geral' })
  expect(body).toEqual({ email: 'ana@exemplo.test', display_name: 'Ana Fictícia', password: 'uma senha comprida' })
  await waitFor(() => expect(localStorage.getItem('flowbank.user')).toBe(me.id))
})

it.each([
  [409, 'email_taken'],
  [400, 'invalid_request'],
  [403, 'cross_origin'],
  [429, 'rate_limited'],
  [500, 'internal_error'],
  [503, 'temporarily_unavailable'],
])('%i %s: mostra a mensagem e continua na tela', async (status, code) => {
  server.use(problem('post', '/users', status, code))
  const app = await register()
  expect((await screen.findByRole('alert')).textContent).toContain(`Mensagem de ${code}.`)
  expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Criar conta')
  expect(screen.getByLabelText<HTMLInputElement>('Senha').value).toBe('')
  expect(app.client.getMutationCache().getAll()).toEqual([])
})

it('422 liga cada mensagem ao seu campo', async () => {
  server.use(
    problem('post', '/users', 422, 'validation_failed', { fields: { password: 'Senha muito comum.', display_name: 'Nome vazio.' } }),
  )
  await register()
  await waitFor(() => expect(screen.getByLabelText('Senha').getAttribute('aria-invalid')).toBe('true'))
  expect(screen.getByLabelText('Seu nome').getAttribute('aria-invalid')).toBe('true')
})
