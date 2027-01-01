import { act, screen, waitFor } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { describe, expect, it, vi } from 'vitest'
import { me } from './mocks'
import { open, problem, setup } from './testing'

const server = setup()
const h1 = (name: string) => screen.findByRole('heading', { level: 1, name })

async function login() {
  const app = open('/entrar')
  await app.user.type(screen.getByLabelText('E-mail'), 'ana@exemplo.test')
  await app.user.type(screen.getByLabelText('Senha'), 'uma senha comprida')
  await app.user.click(screen.getByRole('button', { name: 'Entrar' }))
  return app
}

describe('entrar', () => {
  it('manda e-mail e senha, abre o início e grava o usuário', async () => {
    let body: unknown
    server.use(
      http.post('*/v1/sessions', async ({ request }) => {
        body = await request.json()
        return HttpResponse.json({ stage: 'full' })
      }),
    )
    await login()
    await h1('Visão geral')
    expect(body).toEqual({ email: 'ana@exemplo.test', password: 'uma senha comprida' })
    await waitFor(() => expect(localStorage.getItem('flowbank.user')).toBe(me.id))
  })

  it.each([
    [401, 'invalid_credentials'],
    [400, 'invalid_request'],
    [403, 'cross_origin'],
    [429, 'rate_limited'],
    [500, 'internal_error'],
    [503, 'temporarily_unavailable'],
  ])('%i %s: mostra a mensagem e continua na tela', async (status, code) => {
    server.use(problem('post', '/sessions', status, code))
    const app = await login()
    expect((await screen.findByRole('alert')).textContent).toContain(`Mensagem de ${code}.`)
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Entrar')
    // Senha não fica depois da tentativa, nem no campo nem no cache.
    expect(screen.getByLabelText<HTMLInputElement>('Senha').value).toBe('')
    expect(app.client.getMutationCache().getAll()).toEqual([])
    expect(localStorage.getItem('flowbank.user')).toBeNull()
  })

  it('422 liga a mensagem ao campo', async () => {
    server.use(problem('post', '/sessions', 422, 'validation_failed', { fields: { email: 'E-mail inválido.' } }))
    await login()
    await waitFor(() => expect(screen.getByLabelText('E-mail').getAttribute('aria-invalid')).toBe('true'))
  })
})

describe('código de acesso', () => {
  async function toCode() {
    server.use(http.post('*/v1/sessions', () => HttpResponse.json({ stage: 'second_factor' })))
    const app = await login()
    await h1('Código de acesso')
    return app
  }
  async function send(app: Awaited<ReturnType<typeof toCode>>, code: string) {
    await app.user.type(screen.getByLabelText('Código'), code)
    await app.user.click(screen.getByRole('button', { name: 'Continuar' }))
  }

  it('aceita o código como foi colado e só então grava o usuário', async () => {
    let body: unknown
    server.use(
      http.post('*/v1/sessions/current/second-factor', async ({ request }) => {
        body = await request.json()
        return HttpResponse.json({ stage: 'full' })
      }),
    )
    const app = await toCode()
    expect(localStorage.getItem('flowbank.user')).toBeNull()
    await send(app, 'abcd-efgh 2345')
    await h1('Visão geral')
    expect(body).toEqual({ code: 'abcd-efgh 2345' })
  })

  it('depois de entrar, Voltar não mostra a tela do código', async () => {
    const app = await toCode()
    await send(app, '123456')
    await h1('Visão geral')
    await act(() => app.router.navigate(-1))
    await h1('Entrar')
  })

  it('401 invalid_code com a sessão já completa vai para o início', async () => {
    server.use(problem('post', '/sessions/current/second-factor', 401, 'invalid_code'))
    const app = await toCode()
    await send(app, '123456')
    await h1('Visão geral')
    await act(() => app.router.navigate(-1))
    await h1('Entrar')
  })

  it('401 invalid_code sem conseguir consultar a sessão mostra a mensagem do código', async () => {
    server.use(
      problem('post', '/sessions/current/second-factor', 401, 'invalid_code'),
      problem('get', '/me', 503, 'temporarily_unavailable'),
    )
    const app = await toCode()
    await send(app, '123456')
    expect((await screen.findByRole('alert')).textContent).toContain('Mensagem de invalid_code.')
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Código de acesso')
  })

  it.each([
    [401, 'invalid_code'],
    [429, 'rate_limited'],
    [422, 'validation_failed'],
    [503, 'temporarily_unavailable'],
  ])('%i %s: mostra a mensagem e continua', async (status, code) => {
    server.use(
      problem('post', '/sessions/current/second-factor', status, code, { retryAfter: 30 }),
      // Sessão pela metade: só aceita o código e a saída.
      problem('get', '/me', 401, 'unauthenticated'),
    )
    const app = await toCode()
    await send(app, '123456')
    expect((await screen.findByRole('alert')).textContent).toContain(`Mensagem de ${code}.`)
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Código de acesso')
    expect(screen.getByLabelText<HTMLInputElement>('Código').value).toBe('')
    expect(app.client.getMutationCache().getAll()).toEqual([])
  })

  it('avisa, antes do envio, para não gastar o último código de recuperação', async () => {
    await toCode()
    expect(screen.getByText(/último código de recuperação.*dois administradores/)).toBeTruthy()
  })

  it('401 unauthenticated volta para entrar', async () => {
    server.use(problem('post', '/sessions/current/second-factor', 401, 'unauthenticated'))
    const app = await toCode()
    await send(app, '123456')
    await h1('Entrar')
    expect(screen.getByRole('alert').textContent).toMatch(/Sua sessão terminou: passou do tempo/)
  })
})

describe('portão da sessão', () => {
  it('401 no GET /me leva ao login', async () => {
    server.use(problem('get', '/me', 401, 'unauthenticated'))
    const { router } = open('/')
    await h1('Entrar')
    expect(router.state.location.pathname).toBe('/entrar')
  })

  it('401 em uma consulta, confirmado pelo GET /me, leva ao login', async () => {
    const { client } = open('/')
    await h1('Visão geral')
    server.use(problem('get', '/dashboard', 401, 'unauthenticated'), problem('get', '/me', 401, 'unauthenticated'))
    await act(() => client.refetchQueries({ queryKey: ['dashboard'] }))
    await h1('Entrar')
  })

  it('outra falha mostra a mensagem e deixa tentar de novo', async () => {
    server.use(problem('get', '/me', 503, 'temporarily_unavailable', { once: true }))
    const { user } = open('/')
    expect((await screen.findByRole('alert')).textContent).toContain('Mensagem de temporarily_unavailable.')
    await user.click(screen.getByRole('button', { name: 'Tentar de novo' }))
    await h1('Visão geral')
  })

  it('usuário diferente no GET /me limpa o cache e recarrega', async () => {
    const reload = vi.fn()
    vi.stubGlobal('location', { ...window.location, origin: window.location.origin, reload })
    const { client } = open('/')
    await h1('Visão geral')
    server.use(http.get('*/v1/me', () => HttpResponse.json({ ...me, id: '019b5170-0a00-7000-8000-000000000099' })))
    await act(() => client.refetchQueries({ queryKey: ['me'] }))
    await waitFor(() => expect(reload).toHaveBeenCalledOnce())
    vi.unstubAllGlobals()
  })
})

describe('sair', () => {
  async function logout() {
    const app = open('/')
    await h1('Visão geral')
    await app.user.click(screen.getByRole('button', { name: 'Sair' }))
    return app
  }

  it('encerra, apaga o usuário e volta para entrar', async () => {
    const { client } = await logout()
    await h1('Entrar')
    expect(localStorage.getItem('flowbank.user')).toBeNull()
    expect(client.getQueryData(['me'])).toBeUndefined()
  })

  it('401 ao sair com sessão viva repete o DELETE', async () => {
    let deletes = 0
    server.use(
      http.delete('*/v1/sessions/current', () => {
        deletes++
        return deletes === 1
          ? HttpResponse.json({ title: 'x', status: 401, code: 'unauthenticated' }, { status: 401 })
          : new HttpResponse(null, { status: 204 })
      }),
    )
    await logout()
    await h1('Entrar')
    expect(deletes).toBe(2)
  })

  it('401 ao sair sem sessão não repete', async () => {
    let deletes = 0
    server.use(
      http.delete('*/v1/sessions/current', () => {
        deletes++
        server.use(problem('get', '/me', 401, 'unauthenticated'))
        return HttpResponse.json({ title: 'x', status: 401, code: 'unauthenticated' }, { status: 401 })
      }),
    )
    await logout()
    await h1('Entrar')
    expect(deletes).toBe(1)
  })

  it.each([
    [403, 'cross_origin'],
    [503, 'temporarily_unavailable'],
    [500, 'internal_error'],
  ])('%i %s: avisa e continua dentro', async (status, code) => {
    server.use(problem('delete', '/sessions/current', status, code))
    await logout()
    expect((await screen.findByRole('alert')).textContent).toContain(`Mensagem de ${code}.`)
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Visão geral')
  })
})

it('localStorage que recusa não derruba o início nem prende na saída', async () => {
  const refuse = () => {
    throw new DOMException('cheio', 'QuotaExceededError')
  }
  vi.spyOn(Storage.prototype, 'setItem').mockImplementation(refuse)
  vi.spyOn(Storage.prototype, 'removeItem').mockImplementation(refuse)
  const { user } = open('/')
  await h1('Visão geral')
  await user.click(screen.getByRole('button', { name: 'Sair' }))
  await h1('Entrar')
})
