import { act, screen, waitFor, within } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { describe, expect, it } from 'vitest'
import { me } from '../auth/mocks'
import { open, problem, setup } from '../auth/testing'

const server = setup()
const h1 = (name: string) => screen.findByRole('heading', { level: 1, name })
const alertText = async () => (await screen.findByRole('alert')).textContent
const enabled = () =>
  server.use(
    http.get('*/v1/me', () =>
      HttpResponse.json({ ...me, second_factor_enabled: true, second_factor_trusted_at: '2026-12-20T12:00:00Z', recovery_codes_left: 7 }),
    ),
  )
// Grava o que foi enviado; a resposta continua sendo a do mock padrão.
function record(method: 'post' | 'put' | 'delete', path: string) {
  const bodies: unknown[] = []
  server.use(
    http[method](`*/v1${path}`, async ({ request }) => {
      bodies.push(method === 'delete' ? null : await request.json())
      return undefined
    }),
  )
  return bodies
}

describe('trocar a senha', () => {
  async function change() {
    const app = open('/seguranca')
    await h1('Segurança')
    await app.user.type(await screen.findByLabelText('Senha atual'), 'a senha antiga 1')
    await app.user.type(screen.getByLabelText('Senha nova'), 'a senha nova 123')
    await app.user.click(screen.getByRole('button', { name: 'Trocar senha' }))
    return app
  }

  it('envia, avisa e limpa os campos', async () => {
    const bodies = record('put', '/me/password')
    await change()
    await screen.findByText(/Senha trocada/)
    expect(bodies).toEqual([{ current_password: 'a senha antiga 1', new_password: 'a senha nova 123' }])
    expect((screen.getByLabelText('Senha atual') as HTMLInputElement).value).toBe('')
  })

  it('403 step_up_required pede o código e reenvia', async () => {
    const codes = record('post', '/sessions/current/step-up')
    server.use(problem('put', '/me/password', 403, 'step_up_required', { once: true }))
    const { user } = await change()
    const dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByLabelText('Código de 6 dígitos'), '123456')
    await user.click(within(dialog).getByRole('button', { name: 'Confirmar' }))
    await screen.findByText(/Senha trocada/)
    expect(codes).toEqual([{ code: '123456' }])
  })

  it.each([
    [401, 'invalid_code'],
    [429, 'rate_limited'],
    [403, 'cross_origin'],
  ])('código recusado com %i %s: a mensagem fica no diálogo', async (status, code) => {
    server.use(problem('put', '/me/password', 403, 'step_up_required'), problem('post', '/sessions/current/step-up', status, code))
    const { user } = await change()
    const dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByLabelText('Código de 6 dígitos'), '123456')
    await user.click(within(dialog).getByRole('button', { name: 'Confirmar' }))
    expect((await within(dialog).findByRole('alert')).textContent).toContain(`Mensagem de ${code}.`)
  })

  it('senha errada diz só isso: a tela não pede e-mail', async () => {
    server.use(problem('put', '/me/password', 401, 'invalid_credentials'))
    await change()
    expect(await alertText()).toBe('Senha incorreta.')
  })

  it.each([
    [422, 'validation_failed'],
    [429, 'rate_limited'],
    [403, 'cross_origin'],
    [503, 'temporarily_unavailable'],
  ])('%i %s: mostra a mensagem', async (status, code) => {
    server.use(problem('put', '/me/password', status, code))
    const app = await change()
    expect(await alertText()).toContain(`Mensagem de ${code}.`)
    expect(screen.getByLabelText<HTMLInputElement>('Senha atual').value).toBe('')
    expect(screen.getByLabelText<HTMLInputElement>('Senha nova').value).toBe('')
    expect(app.client.getMutationCache().getAll()).toEqual([])
  })

  it('401 unauthenticated leva ao login', async () => {
    server.use(
      http.put('*/v1/me/password', () => {
        server.use(problem('get', '/me', 401, 'unauthenticated'))
        return HttpResponse.json({ title: 'x', status: 401, code: 'unauthenticated' }, { status: 401 })
      }),
    )
    await change()
    await h1('Entrar')
  })
})

describe('outras sessões e segundo fator ligado', () => {
  it('encerra as outras sessões e avisa', async () => {
    const calls = record('delete', '/sessions/others')
    const { user } = open('/seguranca')
    await user.click(await screen.findByRole('button', { name: 'Encerrar as outras sessões' }))
    await screen.findByText('As outras sessões foram encerradas.')
    expect(calls).toHaveLength(1)
  })

  it.each([
    [403, 'cross_origin'],
    [500, 'internal_error'],
  ])('encerrar com %i %s mostra a mensagem', async (status, code) => {
    server.use(problem('delete', '/sessions/others', status, code))
    const { user } = open('/seguranca')
    await user.click(await screen.findByRole('button', { name: 'Encerrar as outras sessões' }))
    expect(await alertText()).toContain(`Mensagem de ${code}.`)
  })

  it('mostra quantos códigos restam e desliga depois de confirmar e digitar o código', async () => {
    enabled()
    const calls = record('delete', '/me/second-factor')
    server.use(problem('delete', '/me/second-factor', 403, 'step_up_required', { once: true }))
    const { user } = open('/seguranca')
    await screen.findByText(/Restam 7 códigos de recuperação/)
    await user.click(screen.getByRole('button', { name: 'Desligar o segundo fator' }))
    expect(calls).toHaveLength(0)
    await user.click(screen.getByRole('button', { name: 'Desligar' }))
    await user.type(await screen.findByLabelText('Código de 6 dígitos'), '123456')
    await user.click(screen.getByRole('button', { name: 'Confirmar' }))
    await screen.findByText('Segundo fator desligado.')
    expect(calls).toHaveLength(1)
  })
})

describe('segundo fator', () => {
  async function start(code?: string) {
    const app = open('/seguranca/segundo-fator')
    await app.user.type(await screen.findByLabelText('Sua senha'), 'a senha atual 12')
    if (code) await app.user.type(screen.getByLabelText('Código atual ou de recuperação'), code)
    await app.user.click(screen.getByRole('button', { name: 'Continuar' }))
    return app
  }
  async function confirm(app: Awaited<ReturnType<typeof start>>) {
    await app.user.type(await screen.findByLabelText('Código do aplicativo'), '123456')
    await app.user.click(screen.getByRole('button', { name: 'Continuar' }))
  }

  it('mostra o QR em SVG e a chave, confirma e mostra os códigos uma vez, sem gravar nada', async () => {
    const bodies = record('post', '/me/second-factor')
    const app = await start()
    await h1('Leia o QR code')
    expect(screen.getByRole('img', { name: 'QR code do segundo fator' }).querySelector('path')!.getAttribute('d')).toMatch(/^M/)
    expect(screen.getByText('JBSW Y3DP EHPK 3PXP')).toBeTruthy()
    expect(bodies).toEqual([{ password: 'a senha atual 12' }])
    await confirm(app)
    await h1('Guarde os códigos de recuperação')
    expect(screen.getAllByRole('listitem').filter((li) => li.textContent!.startsWith('FICT-'))).toHaveLength(10)
    expect(Object.values(localStorage).join()).not.toMatch(/JBSW|FICT/)
    const done = screen.getByRole<HTMLButtonElement>('button', { name: 'Concluir' })
    expect(done.disabled).toBe(true)
    await app.user.click(screen.getByLabelText('Guardei os códigos em um lugar seguro'))
    await app.user.click(done)
    await h1('Segurança')
    expect(screen.queryByText(/FICT-/)).toBeNull()
  })

  it('na troca, avisa antes que o código é gasto e o envia', async () => {
    enabled()
    const bodies = record('post', '/me/second-factor')
    open('/seguranca/segundo-fator')
    await screen.findByText(/é gasto ao começar, mesmo que a troca não termine/)
    expect(bodies).toEqual([])
  })

  it('na troca, manda senha e código', async () => {
    enabled()
    const bodies = record('post', '/me/second-factor')
    await start('ABCD-EFGH')
    await h1('Leia o QR code')
    expect(bodies).toEqual([{ password: 'a senha atual 12', code: 'ABCD-EFGH' }])
  })

  it.each([
    ['ligar', undefined],
    ['trocar', 'ABCD-EFGH'],
  ])('%s com a senha errada diz só isso: a tela não pede e-mail', async (_name, code) => {
    if (code) enabled()
    server.use(problem('post', '/me/second-factor', 401, 'invalid_credentials'))
    await start(code)
    expect(await alertText()).toBe('Senha incorreta.')
  })

  it.each([
    [401, 'invalid_code'],
    [422, 'validation_failed'],
    [429, 'rate_limited'],
    [503, 'temporarily_unavailable'],
  ])('começar com %i %s mostra a mensagem', async (status, code) => {
    server.use(problem('post', '/me/second-factor', status, code))
    const app = await start()
    expect(await alertText()).toContain(`Mensagem de ${code}.`)
    expect(screen.getByLabelText<HTMLInputElement>('Sua senha').value).toBe('')
    expect(app.client.getMutationCache().getAll()).toEqual([])
  })

  it.each([
    [401, 'invalid_code'],
    [429, 'rate_limited'],
    [403, 'cross_origin'],
  ])('confirmar com %i %s mostra a mensagem e continua no QR', async (status, code) => {
    server.use(problem('post', '/me/second-factor/confirm', status, code))
    await confirm(await start())
    expect(await alertText()).toContain(`Mensagem de ${code}.`)
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Leia o QR code')
  })

  it('confirmar sem resposta diz que o segundo fator pode ter sido ligado', async () => {
    server.use(problem('post', '/me/second-factor/confirm', 503, 'temporarily_unavailable'))
    await confirm(await start())
    await waitFor(() => expect(screen.getByText(/pode ter sido ligado/)).toBeTruthy())
  })
})

describe('códigos de recuperação não se perdem sem querer', () => {
  async function toQr() {
    const app = open('/seguranca')
    await app.user.click(await screen.findByRole('link', { name: 'Ligar o segundo fator' }))
    await app.user.type(await screen.findByLabelText('Sua senha'), 'a senha atual 12')
    await app.user.click(screen.getByRole('button', { name: 'Continuar' }))
    await app.user.type(await screen.findByLabelText('Código do aplicativo'), '123456')
    return app
  }
  const send = (app: Awaited<ReturnType<typeof toQr>>) => app.user.click(screen.getByRole('button', { name: 'Continuar' }))
  const codes = () => screen.queryAllByText(/^FICT-/)

  it('com a confirmação em voo não há Voltar, e sair pergunta antes', async () => {
    let release!: () => void
    const gate = new Promise<void>((resolve) => (release = resolve))
    server.use(
      http.post('*/v1/me/second-factor/confirm', async () => {
        await gate
        return undefined
      }),
    )
    const app = await toQr()
    await send(app)
    expect(screen.queryByRole('button', { name: 'Voltar' })).toBeNull()
    await app.user.click(screen.getByRole('link', { name: 'Carteiras' }))
    await app.user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Ficar' }))
    expect(app.router.state.location.pathname).toBe('/seguranca/segundo-fator')
    release()
    await h1('Guarde os códigos de recuperação')
  })

  it.each(['menu', 'histórico'])('com a caixa desmarcada, sair pelo %s pergunta antes', async (how) => {
    const app = await toQr()
    await send(app)
    await h1('Guarde os códigos de recuperação')
    const leave = () =>
      how === 'menu' ? app.user.click(screen.getByRole('link', { name: 'Carteiras' })) : act(() => app.router.navigate(-1))
    await leave()
    await app.user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Ficar' }))
    expect(codes()).toHaveLength(10)
    await leave()
    await app.user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Sair sem guardar' }))
    await h1(how === 'menu' ? 'Carteiras' : 'Segurança')
    expect(codes()).toHaveLength(0)
    expect(Object.values(localStorage).join()).not.toMatch(/JBSW|FICT/)
  })

  it('o botão Sair não pergunta', async () => {
    const app = await toQr()
    await send(app)
    await h1('Guarde os códigos de recuperação')
    await app.user.click(screen.getByRole('button', { name: 'Sair' }))
    await h1('Entrar')
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('erro de digitação mantém o QR e oferece recomeçar quando a pessoa quiser', async () => {
    server.use(problem('post', '/me/second-factor/confirm', 401, 'invalid_code'))
    const app = await toQr()
    await send(app)
    await screen.findByText(/Se o prazo venceu/)
    expect(screen.getByRole('img', { name: 'QR code do segundo fator' })).toBeTruthy()
    await app.user.click(screen.getByRole('button', { name: 'Recomeçar' }))
    await h1('Segundo fator')
  })
})
