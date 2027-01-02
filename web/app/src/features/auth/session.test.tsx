// Quando a sessão acaba ou troca, e o que pode aparecer enquanto isso não está decidido.
import { focusManager } from '@tanstack/react-query'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import { delay, http, HttpResponse } from 'msw'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api } from '../../api'
import { me } from './mocks'
import { leaving, signal } from './session'
import { open, problem, setup } from './testing'

const server = setup()
afterEach(() => {
  vi.unstubAllGlobals()
  focusManager.setFocused(undefined)
})

const bia = { ...me, id: '019b5170-0a00-7000-8000-000000000099', display_name: 'Bia Outra' }
// Nome, saldo e transação da Ana nos mocks.
const ANA = /Ana Fictícia|1\.234,56|Bruno Fictício/
const h1 = (name: string) => screen.findByRole('heading', { level: 1, name })

// O que está à vista: sem os trechos escondidos nem os diálogos fechados.
function visible() {
  const body = document.body.cloneNode(true) as HTMLElement
  body.querySelectorAll('[hidden], dialog:not([open])').forEach((node) => node.remove())
  return body.textContent!
}
// Guarda o que esteve à vista em qualquer instante daqui em diante.
function watch() {
  const seen: string[] = [visible()]
  const observer = new MutationObserver(() => seen.push(visible()))
  observer.observe(document.body, { subtree: true, childList: true, characterData: true, attributes: true })
  return () => {
    observer.disconnect()
    return seen.join('\n')
  }
}
// Segura a resposta até o teste soltar.
function held(method: 'get' | 'post' | 'delete', path: string, response: () => Response) {
  let release!: () => void
  const gate = new Promise<void>((resolve) => (release = resolve))
  let calls = 0
  server.use(
    http[method](`*/v1${path}`, async () => {
      calls++
      await gate
      return response()
    }),
  )
  return { release: () => act(async () => release()), calls: () => calls }
}
const unauthenticated = () => HttpResponse.json({ title: 'Sessão encerrada.', status: 401, code: 'unauthenticated' }, { status: 401 })
const stubReload = () => {
  const seenAtReload: string[] = []
  vi.stubGlobal('location', { ...window.location, origin: window.location.origin, reload: () => seenAtReload.push(visible()) })
  return seenAtReload
}
const leaveAndReturn = () => {
  act(() => focusManager.setFocused(false))
  act(() => focusManager.setFocused(true))
}
const pause = () => act(() => new Promise((resolve) => setTimeout(resolve, 100)))
async function home() {
  const app = open('/')
  await screen.findByText(/Bruno Fictício/)
  return app
}

async function login({ user }: Pick<ReturnType<typeof open>, 'user'>) {
  await user.type(screen.getByLabelText('E-mail'), 'ana@exemplo.test')
  await user.type(screen.getByLabelText('Senha'), 'uma senha comprida')
  await user.click(screen.getByRole('button', { name: 'Entrar' }))
}

describe('sessão que acabou', () => {
  it.each(['pendente', 'com 503'])('401 em carteiras sai, limpa tudo e Voltar não mostra nada (GET /me %s)', async (second) => {
    localStorage.setItem('flowbank.pending', 'fica')
    const { client, router } = await home()
    await act(() => router.navigate('/carteiras'))
    await screen.findByRole('link', { name: /Principal/ })
    server.use(problem('get', '/wallets', 401, 'unauthenticated'), problem('get', '/me', 401, 'unauthenticated'))
    await act(() => client.refetchQueries({ queryKey: ['wallets'] }))
    await h1('Entrar')
    expect(client.getQueryCache().getAll()).toEqual([])
    expect(client.getMutationCache().getAll()).toEqual([])
    expect(localStorage.getItem('flowbank.user')).toBeNull()
    expect(localStorage.getItem('flowbank.pending')).toBe('fica')

    if (second === 'pendente') held('get', '/me', unauthenticated)
    else server.use(problem('get', '/me', 503, 'temporarily_unavailable'))
    const seen = watch()
    await act(() => router.navigate(-1))
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)))
    await act(() => router.navigate('/'))
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)))
    expect(seen()).not.toMatch(ANA)
  })

  it('401 dentro do diálogo do código sai do mesmo jeito', async () => {
    server.use(problem('put', '/me/password', 403, 'step_up_required'))
    const { client, router, user } = open('/seguranca')
    await user.type(await screen.findByLabelText('Senha atual'), 'a senha antiga 1')
    await user.type(screen.getByLabelText('Senha nova'), 'a senha nova 123')
    await user.click(screen.getByRole('button', { name: 'Trocar senha' }))
    await user.type(await screen.findByLabelText('Código de 6 dígitos'), '123456')
    server.use(problem('post', '/sessions/current/step-up', 401, 'unauthenticated'), problem('get', '/me', 401, 'unauthenticated'))
    await user.click(screen.getByRole('button', { name: 'Confirmar' }))
    await h1('Entrar')
    expect(client.getQueryCache().getAll()).toEqual([])
    expect(screen.queryByRole('dialog')).toBeNull()
    await act(() => router.navigate(-1))
    await h1('Entrar')
  })
})

describe('outra pessoa, com o evento perdido', () => {
  it('GET /me chega primeiro: nada da Ana nem da Bia na hora de recarregar', async () => {
    const atReload = stubReload()
    const { client } = await home()
    server.use(http.get('*/v1/me', () => HttpResponse.json(bia)))
    held('get', '/dashboard', () => HttpResponse.json({ total_balance_cents: 1, in_cents: 0, out_cents: 0, days: [] }))
    const seen = watch()
    await act(() => client.refetchQueries({ queryKey: ['me'] }))
    await waitFor(() => expect(atReload).toHaveLength(1))
    expect(atReload[0]).not.toMatch(ANA)
    expect(atReload[0]).not.toContain('Bia')
    expect(seen()).not.toContain('Bia')
  })

  it.each(['volta do foco', 'atualização com o marcador já trocado'])('o painel chega antes do GET /me (%s)', async (how) => {
    const atReload = stubReload()
    const { client } = await home()
    const who = held('get', '/me', () => HttpResponse.json(bia))
    server.use(http.get('*/v1/dashboard', () => HttpResponse.json({ total_balance_cents: 999999, in_cents: 0, out_cents: 0, days: [] })))
    if (how === 'volta do foco') {
      act(() => focusManager.setFocused(false))
      act(() => focusManager.setFocused(true))
    } else {
      localStorage.setItem('flowbank.user', bia.id)
      await act(() => client.refetchQueries({ queryKey: ['dashboard'] }))
    }
    await waitFor(() => expect(client.getQueryData(['dashboard'])).toMatchObject({ total_balance_cents: 999999 }))
    expect(visible()).not.toMatch(ANA)
    expect(visible()).not.toContain('9.999,99')
    await who.release()
    await waitFor(() => expect(atReload).toHaveLength(1))
    expect(atReload[0]).not.toMatch(ANA)
    // O marcador é da pessoa nova: apagá-lo derrubaria a aba em que ela entrou.
    if (how !== 'volta do foco') expect(localStorage.getItem('flowbank.user')).toBe(bia.id)
  })

  it('o evento de outra aba tira a área protegida antes de recarregar', async () => {
    const { App, queryClient } = await import('../../App')
    const atReload: string[] = []
    render(<App reload={() => atReload.push(visible())} />)
    await screen.findByText(/Bruno Fictício/)
    act(() => void window.dispatchEvent(new StorageEvent('storage', { key: 'flowbank.user' })))
    expect(atReload).toHaveLength(1)
    // Quem mudou o marcador foi a outra aba: apagá-lo aqui faria recarregar a que está em uso.
    expect(localStorage.getItem('flowbank.user')).toBe(me.id)
    expect(atReload[0]).not.toMatch(ANA)
    expect(queryClient.getQueryCache().getAll()).toEqual([])
  })

  it('o 401 de uma conferência em voo não apaga o marcador depois do evento de outra aba', async () => {
    const { client, router } = await home()
    const who = held('get', '/me', unauthenticated)
    server.use(http.get('*/v1/wallets', unauthenticated))
    await act(() => client.refetchQueries({ queryKey: ['wallets'] }))
    await waitFor(() => expect(who.calls()).toBe(1))
    act(() => signal('drop'))
    localStorage.setItem('flowbank.user', bia.id)
    await who.release()
    await pause()
    expect(localStorage.getItem('flowbank.user')).toBe(bia.id)
    expect(router.state.location.pathname).toBe('/')
  })

  it.each([
    ['outra pessoa', 'nesta aba', bia],
    ['outra pessoa', 'em outra aba', bia],
    ['a mesma pessoa', 'nesta aba', me],
  ])('uma conferência antiga não apaga o marcador nem os dados de quem entrou depois (%s, %s)', async (_, where, next) => {
    const { client, router, user } = await home()
    const old = held('get', '/me', unauthenticated)
    server.use(http.get('*/v1/wallets', unauthenticated, { once: true }))
    await act(() => client.refetchQueries({ queryKey: ['wallets'] }))
    await waitFor(() => expect(old.calls()).toBe(1))
    await act(() => router.navigate('/entrar'))
    server.use(http.get('*/v1/me', () => HttpResponse.json(next)))
    if (where === 'nesta aba') {
      await user.type(await screen.findByLabelText('E-mail'), next.email)
      await user.type(screen.getByLabelText('Senha'), 'a senha de quem entra')
      await user.click(screen.getByRole('button', { name: 'Entrar' }))
      await waitFor(() => expect(client.getQueryData(['me'])).toEqual(next))
    } else localStorage.setItem('flowbank.user', next.id)
    const kept = client.getQueryCache().getAll().length
    await old.release()
    await pause()
    expect(localStorage.getItem('flowbank.user')).toBe(next.id)
    expect(client.getQueryCache().getAll()).toHaveLength(kept)
  })
})

describe('401 de uma conferência que cruzou com uma escrita', () => {
  // O servidor troca o token ao tratar a escrita (o código, o segundo fator e também a senha); o navegador
  // só conhece o novo quando a resposta chega.
  function rotating(path: string, response: () => Response) {
    let valid = 0
    let cookie = 0
    let writes = 0
    let puts = 0
    let checks = 0
    let deletes = 0
    const unlock = { write: () => {}, check: () => {} }
    const gates = {
      write: new Promise<void>((resolve) => (unlock.write = resolve)),
      check: new Promise<void>((resolve) => (unlock.check = resolve)),
    }
    server.use(
      http.get('*/v1/me', async () => {
        const sent = cookie
        checks++
        await gates.check
        await delay(20)
        return sent === valid ? HttpResponse.json(me) : unauthenticated()
      }),
      http.post(`*/v1${path}`, async () => {
        writes++
        valid++
        await gates.write
        cookie = valid
        return response()
      }),
      http.put('*/v1/me/password', async () => {
        puts++
        valid++
        await delay(40)
        cookie = valid
        return new HttpResponse(null, { status: 204 })
      }),
      http.delete('*/v1/sessions/current', () => {
        deletes++
        if (cookie !== valid) return unauthenticated()
        valid = NaN
        return new HttpResponse(null, { status: 204 })
      }),
    )
    return {
      // NaN não é igual a cookie nenhum: a sessão acabou.
      expire: () => void (valid = NaN),
      alive: () => !Number.isNaN(valid),
      deletes: () => deletes,
      release: (which: 'write' | 'check') => act(async () => unlock[which]()),
      writes: () => [writes, puts],
      checks: () => checks,
    }
  }
  async function askedForCode() {
    server.use(problem('put', '/me/password', 403, 'step_up_required'))
    const app = open('/seguranca')
    await app.user.type(await screen.findByLabelText('Senha atual'), 'a senha antiga 1')
    await app.user.type(screen.getByLabelText('Senha nova'), 'a senha nova 123')
    await app.user.click(screen.getByRole('button', { name: 'Trocar senha' }))
    await app.user.type(await screen.findByLabelText('Código de 6 dígitos'), '123456')
    return { ...app, confirm: () => app.user.click(screen.getByRole('button', { name: 'Confirmar' })) }
  }

  it('volta do foco com o código em voo: continua, e a senha trocada aparece', async () => {
    const app = await askedForCode()
    const token = rotating('/sessions/current/step-up', () => HttpResponse.json({ stage: 'full' }))
    await app.confirm()
    leaveAndReturn()
    await token.release('check')
    await pause()
    expect(app.router.state.location.pathname).toBe('/seguranca')
    const checks = token.checks()
    await token.release('write')
    await waitFor(() => expect(visible()).toContain('Senha trocada'))
    expect(app.router.state.location.pathname).toBe('/seguranca')
    expect(localStorage.getItem('flowbank.user')).toBe(me.id)
    // Um reenvio da senha, que a pessoa pediu ao confirmar o código, e uma conferência a mais.
    expect([...token.writes(), token.checks() - checks]).toEqual([1, 1, 1])
  })

  it('código confirmado durante a conferência: continua, e a senha trocada aparece', async () => {
    const app = await askedForCode()
    const token = rotating('/sessions/current/step-up', () => HttpResponse.json({ stage: 'full' }))
    leaveAndReturn()
    await waitFor(() => expect(token.checks()).toBeGreaterThan(0))
    await pause()
    await token.release('write')
    await app.confirm()
    await waitFor(() => expect(token.writes()).toEqual([1, 1]))
    const checks = token.checks()
    await token.release('check')
    await waitFor(() => expect(visible()).toContain('Senha trocada'))
    expect(app.router.state.location.pathname).toBe('/seguranca')
    expect([...token.writes(), token.checks() - checks]).toEqual([1, 1, 1])
  })

  async function confirmInFlight(response: () => Response) {
    const app = open('/seguranca/segundo-fator')
    await app.user.type(await screen.findByLabelText('Sua senha'), 'a senha atual 12')
    await app.user.click(screen.getByRole('button', { name: 'Continuar' }))
    await app.user.type(await screen.findByLabelText('Código do aplicativo'), '123456')
    const token = rotating('/me/second-factor/confirm', response)
    await app.user.click(screen.getByRole('button', { name: 'Continuar' }))
    await waitFor(() => expect(token.writes()).toEqual([1, 0]))
    return { ...app, token }
  }
  async function confirming(response: () => Response) {
    const app = await confirmInFlight(response)
    leaveAndReturn()
    await app.token.release('check')
    await pause()
    expect(app.router.state.location.pathname).toBe('/seguranca/segundo-fator')
    return app
  }

  it('confirmação do segundo fator em voo: os dez códigos aparecem', async () => {
    const { token } = await confirming(() =>
      HttpResponse.json({ recovery_codes: Array.from({ length: 10 }, (_, i) => `FICT-CIO0-000${i}`) }),
    )
    await token.release('write')
    await waitFor(() => expect(visible().match(/FICT-/g)).toHaveLength(10))
    expect(token.writes()).toEqual([1, 0])
  })

  it('sessão vencida de verdade com uma escrita em voo: sai quando ela termina', async () => {
    const { token, client } = await confirming(unauthenticated)
    const checks = held('get', '/me', unauthenticated)
    await checks.release()
    await token.release('write')
    await h1('Entrar')
    expect(client.getQueryCache().getAll()).toEqual([])
    expect(localStorage.getItem('flowbank.user')).toBeNull()
    expect([...token.writes(), checks.calls()]).toEqual([1, 0, 1])
  })

  it.each([
    ['ainda vale: Entrar só aparece com ela encerrada no servidor', true, 2],
    ['já tinha acabado: vai para Entrar sem repetir o DELETE', false, 1],
  ])('Sair com uma escrita em voo, e a sessão %s', async (_, valid, deletes) => {
    const { token, router, user } = await confirmInFlight(() =>
      valid ? HttpResponse.json({ recovery_codes: ['FICT-CIO0-0000'] }) : unauthenticated(),
    )
    if (!valid) token.expire()
    await token.release('check')
    const aliveAtLogin: boolean[] = []
    router.subscribe(({ location }) => void (location.pathname === '/entrar' && aliveAtLogin.push(token.alive())))
    await user.click(screen.getByRole('button', { name: 'Sair' }))
    await waitFor(() => expect(token.deletes()).toBe(1))
    await pause()
    expect(aliveAtLogin).toEqual([])
    await token.release('write')
    await h1('Entrar')
    expect(aliveAtLogin).not.toContain(true)
    expect([...token.writes(), token.deletes()]).toEqual([1, 0, deletes])
    expect(localStorage.getItem('flowbank.user')).toBeNull()
  })

  it('Sair com 401 também no DELETE repetido, e a sessão ainda válida: avisa, continua dentro e não insiste', async () => {
    let deletes = 0
    server.use(http.delete('*/v1/sessions/current', () => (deletes++, unauthenticated())))
    const { user, router } = await home()
    await user.click(screen.getByRole('button', { name: 'Sair' }))
    expect((await screen.findByRole('alert')).textContent).toBe('Não foi possível sair. Tente de novo.')
    await pause()
    expect(deletes).toBe(2)
    expect(router.state.location.pathname).toBe('/')
    expect(visible()).toMatch(ANA)
    expect(screen.getByRole<HTMLButtonElement>('button', { name: 'Sair' }).disabled).toBe(false)
  })
})

describe('401 que não prova o fim da sessão', () => {
  it('outra aba trocou o token com a conferência a caminho: pergunta de novo e continua', async () => {
    const { client, router } = await home()
    let checks = 0
    server.use(
      http.get('*/v1/me', () => (++checks === 1 ? unauthenticated() : HttpResponse.json(me))),
      http.get('*/v1/wallets', unauthenticated, { once: true }),
    )
    await act(() => client.refetchQueries({ queryKey: ['wallets'] }))
    await waitFor(() => expect(checks).toBe(2))
    await waitFor(() => expect(visible()).toMatch(ANA))
    expect(router.state.location.pathname).toBe('/')
    expect(localStorage.getItem('flowbank.user')).toBe(me.id)
  })

  it('um GET /me antigo que volta 401 depois do código não derruba', async () => {
    server.use(problem('put', '/me/password', 403, 'step_up_required', { once: true }))
    const { client, router, user } = open('/seguranca')
    await user.type(await screen.findByLabelText('Senha atual'), 'a senha antiga 1')
    await user.type(screen.getByLabelText('Senha nova'), 'a senha nova 123')
    await user.click(screen.getByRole('button', { name: 'Trocar senha' }))
    await screen.findByLabelText('Código de 6 dígitos')
    const stale = held('get', '/me', unauthenticated)
    void client.refetchQueries({ queryKey: ['me'] })
    await waitFor(() => expect(stale.calls()).toBe(1))
    server.resetHandlers()
    await user.type(screen.getByLabelText('Código de 6 dígitos'), '123456')
    await user.click(screen.getByRole('button', { name: 'Confirmar' }))
    await screen.findByText(/Senha trocada/)
    await stale.release()
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)))
    expect(router.state.location.pathname).toBe('/seguranca')
    expect(screen.getByText(/Senha trocada/)).toBeTruthy()
  })

  it('vários 401 juntos conferem uma vez, refazem as consultas e não repetem a escrita', async () => {
    const { client, router } = await home()
    let checks = 0
    let puts = 0
    let dashboards = 0
    const answer = held('get', '/me', () => HttpResponse.json(me))
    server.use(
      http.get('*/v1/dashboard', () => (++dashboards === 1 ? unauthenticated() : undefined)),
      http.get('*/v1/wallets', unauthenticated, { once: true }),
      http.put('*/v1/me/password', () => (puts++, unauthenticated())),
    )
    await act(async () => {
      await client.refetchQueries({ queryKey: ['dashboard'] })
      await client.refetchQueries({ queryKey: ['wallets'] })
      await api.PUT('/me/password', { body: { current_password: 'a', new_password: 'b' } }).catch(() => {})
    })
    checks = answer.calls()
    await answer.release()
    await waitFor(() => expect(dashboards).toBe(2))
    await waitFor(() => expect(visible()).toMatch(ANA))
    expect(checks).toBe(1)
    expect(puts).toBe(1)
    expect(router.state.location.pathname).toBe('/')
  })

  it('conferência que falha não mostra nada nem sai, e "Tentar de novo" retoma', async () => {
    const { client, router, user } = await home()
    server.use(
      problem('get', '/wallets', 401, 'unauthenticated', { once: true }),
      problem('get', '/me', 503, 'temporarily_unavailable', { once: true }),
    )
    await act(() => client.refetchQueries({ queryKey: ['wallets'] }))
    const dialog = await screen.findByRole('dialog')
    expect(dialog.textContent).toContain('Mensagem de temporarily_unavailable.')
    expect(visible()).not.toMatch(ANA)
    expect(router.state.location.pathname).toBe('/')
    await user.click(within(dialog).getByRole('button', { name: 'Tentar de novo' }))
    await waitFor(() => expect(visible()).toMatch(ANA))
  })

  it('a tela que vai sozinha para o login antes da resposta não deixa nada para trás', async () => {
    const { client, router } = await home()
    const who = held('get', '/me', unauthenticated)
    server.use(http.get('*/v1/wallets', unauthenticated))
    await act(() => client.refetchQueries({ queryKey: ['wallets'] }))
    await waitFor(() => expect(who.calls()).toBeGreaterThan(0))
    await act(() => router.navigate('/entrar'))
    await who.release()
    await waitFor(() => expect(client.getQueryCache().getAll()).toEqual([]))
    expect(localStorage.getItem('flowbank.user')).toBeNull()
  })

  it.each(['a conferência', 'a releitura das consultas'])('voltar o foco durante %s esconde e confere de novo', async (during) => {
    const { client } = await home()
    let releaseOld!: () => void
    const old = new Promise<void>((resolve) => (releaseOld = resolve))
    let returned = false
    let checks = 0
    let dashboards = 0
    server.use(
      http.get('*/v1/me', async () => {
        checks++
        // Depois da volta do foco ninguém responde: a tela tem de ficar escondida.
        if (returned) await new Promise(() => {})
        if (during === 'a conferência') await old
        return HttpResponse.json(me)
      }),
      http.get('*/v1/dashboard', async () => {
        if (++dashboards === 1) return unauthenticated()
        await old
        return undefined
      }),
    )
    await act(() => client.refetchQueries({ queryKey: ['dashboard'] }))
    await waitFor(() => expect(during === 'a conferência' ? checks : dashboards - 1).toBeGreaterThan(0))
    returned = true
    act(() => focusManager.setFocused(false))
    act(() => focusManager.setFocused(true))
    await act(() => new Promise((resolve) => setTimeout(resolve, 20)))
    await act(async () => releaseOld())
    await act(() => new Promise((resolve) => setTimeout(resolve, 20)))
    expect(visible()).not.toMatch(ANA)
  })

  it('devolve o foco ao campo depois da conferência', async () => {
    const { user } = open('/seguranca')
    const field = await screen.findByLabelText('Senha atual')
    await user.click(field)
    const who = held('get', '/me', () => HttpResponse.json(me))
    act(() => focusManager.setFocused(false))
    act(() => focusManager.setFocused(true))
    await waitFor(() => expect(field.closest('[hidden]')).not.toBeNull())
    field.blur() // o navegador tira o foco do que é escondido
    await who.release()
    await waitFor(() => expect(document.activeElement).toBe(field))
  })

  it('devolve a rolagem de onde a pessoa estava, mesmo com o foco voltando duas vezes', async () => {
    await home()
    const page = document.documentElement
    page.scrollTop = 3000
    const who = held('get', '/me', () => HttpResponse.json(me))
    for (let returns = 1; returns <= 2; returns++) {
      leaveAndReturn()
      await pause()
      expect(visible()).not.toMatch(ANA)
      page.scrollTop = 0 // o navegador encolhe a página quando a tela é escondida
    }
    await who.release()
    await waitFor(() => expect(visible()).toMatch(ANA))
    expect(page.scrollTop).toBe(3000)
  })

  it('a atualização periódica não esconde a tela', async () => {
    const { client } = await home()
    const seen: boolean[] = []
    const observer = new MutationObserver(() => seen.push(!ANA.test(visible())))
    observer.observe(document.body, { subtree: true, childList: true, characterData: true, attributes: true })
    await act(() => client.refetchQueries())
    observer.disconnect()
    expect(seen).not.toContain(true)
  })
})

describe('por que a tela "Entrar" apareceu', () => {
  const NOTICE = 'Sua sessão terminou: passou do tempo ou foi encerrada em outro aparelho. Entre de novo para continuar.'
  const notice = () => screen.queryByRole('alert')?.textContent
  const expire = () => server.use(problem('get', '/wallets', 401, 'unauthenticated'), problem('get', '/me', 401, 'unauthenticated'))
  async function expired() {
    const app = await home()
    expire()
    await act(() => app.client.refetchQueries({ queryKey: ['wallets'] }))
    await h1('Entrar')
    return app
  }
  it('a sessão acabou com a tela aberta: diz, sem nada da pessoa', async () => {
    await expired()
    expect(notice()).toBe(NOTICE)
    expect(visible()).not.toMatch(ANA)
  })

  it('a mensagem dá lugar ao erro do login, e não volta com o botão Voltar depois de entrar', async () => {
    const app = await expired()
    server.use(problem('post', '/sessions', 401, 'invalid_credentials', { once: true }))
    await login(app)
    await waitFor(() => expect(notice()).toBe('Mensagem de invalid_credentials.'))
    server.resetHandlers()
    await app.user.clear(screen.getByLabelText('E-mail'))
    await login(app)
    await h1('Visão geral')
    await act(() => app.router.navigate(-1))
    await h1('Entrar')
    expect(notice()).toBeUndefined()
  })

  it('a pessoa volta depois, com a sessão já vencida: diz', async () => {
    localStorage.setItem('flowbank.user', me.id)
    expire()
    open('/')
    await h1('Entrar')
    expect(notice()).toBe(NOTICE)
  })

  it('a outra aba, que recarrega quando a sessão acaba nesta, também diz', async () => {
    const { unmount } = await expired()
    unmount()
    open('/')
    await h1('Entrar')
    expect(notice()).toBe(NOTICE)
  })

  it.each(['/entrar', '/'])('quem abre %s sem ter entrado não vê', async (path) => {
    expire()
    open(path)
    await h1('Entrar')
    await pause()
    expect(notice()).toBeUndefined()
  })

  it.each(['viva', 'já vencida'])('quem tocou em "Sair" com a sessão %s não vê, nem a outra aba', async (state) => {
    const { user, unmount } = await home()
    if (state === 'já vencida') server.use(problem('delete', '/sessions/current', 401, 'unauthenticated'))
    expire()
    await user.click(screen.getByRole('button', { name: 'Sair' }))
    await h1('Entrar')
    await pause()
    expect(notice()).toBeUndefined()
    unmount()
    open('/')
    await h1('Entrar')
    expect(notice()).toBeUndefined()
  })

  it('"Sair" com a sessão já vencida não mostra, mesmo que a conferência da tela termine antes da do botão', async () => {
    const { user } = await home()
    let checks = 0
    server.use(
      problem('delete', '/sessions/current', 401, 'unauthenticated'),
      // Cada um pergunta duas vezes, e o botão começa: a segunda pergunta dele é a terceira.
      http.get('*/v1/me', async () => {
        if (++checks === 3) await delay(200)
        return unauthenticated()
      }),
    )
    await user.click(screen.getByRole('button', { name: 'Sair' }))
    await h1('Entrar')
    expect(checks).toBe(4)
    // A resposta atrasada é do botão: sem esperar, o aviso de saída cai no teste seguinte.
    await waitFor(() => expect(leaving.current).toBe(false))
    expect(notice()).toBeUndefined()
  })

  it('uma sessão que acabou antes não explica a saída de agora', async () => {
    const app = await expired()
    expect(notice()).toBe(NOTICE)
    server.resetHandlers()
    await login(app)
    await screen.findByText(/Bruno Fictício/)
    await app.user.click(screen.getByRole('button', { name: 'Sair' }))
    await h1('Entrar')
    app.unmount()
    expire()
    open('/')
    await h1('Entrar')
    expect(notice()).toBeUndefined()
  })
})

describe('"Sair" com a resposta a caminho', () => {
  const done = () => new HttpResponse(null, { status: 204 })
  const title = () => screen.queryByRole('heading', { level: 1 })?.textContent
  const marker = () => localStorage.getItem('flowbank.user')
  async function leaveSlowly(response: () => Response = done) {
    const app = await home()
    const logout = held('delete', '/sessions/current', response)
    await app.user.click(screen.getByRole('button', { name: 'Sair' }))
    await waitFor(() => expect(logout.calls()).toBe(1))
    return { ...app, logout }
  }
  type Slow = Awaited<ReturnType<typeof leaveSlowly>>
  // Como o Voltar do navegador depois de entrar: a área protegida sai da tela, com o botão.
  const goOut = ({ router }: Slow) => act(() => router.navigate('/entrar'))
  // Solta a resposta e espera o botão acabar, para nada sobrar para o teste seguinte.
  async function answer({ logout }: Slow) {
    await logout.release()
    await waitFor(() => expect(leaving.current).toBe(false))
    await pause()
  }
  async function register({ router, user }: Slow) {
    await act(() => router.navigate('/cadastro'))
    await user.type(screen.getByLabelText('E-mail'), 'ana@exemplo.test')
    await user.type(screen.getByLabelText('Seu nome'), 'Ana Fictícia')
    await user.type(screen.getByLabelText('Senha'), 'uma senha comprida')
    await user.click(screen.getByRole('button', { name: 'Criar conta' }))
  }

  // Como o servidor e o navegador: entrar grava o cookie da sessão, a resposta do Sair o apaga, e sem ele o /me é 401.
  function cookie() {
    const jar = { session: true, entries: 0 }
    const enter =
      (body: object, status = 200) =>
      () => {
        jar.entries++
        jar.session = true
        return HttpResponse.json(body, { status })
      }
    server.use(
      http.get('*/v1/me', () => (jar.session ? HttpResponse.json(me) : unauthenticated())),
      http.post('*/v1/users', enter(me, 201)),
      http.post('*/v1/sessions', enter({ stage: 'full' })),
      http.post('*/v1/sessions/current/second-factor', enter({ stage: 'full' })),
    )
    const clear = (response: () => Response) => () => {
      jar.session = false
      return response()
    }
    return { jar, clear }
  }
  // Entrou, e continua dentro depois de a aplicação perguntar de novo quem é.
  async function stayedIn({ client }: Slow) {
    await h1('Visão geral')
    await act(() => client.refetchQueries({ queryKey: ['me'] }))
    await pause()
    expect(title()).toBe('Visão geral')
    expect(marker()).toBe(me.id)
  }
  async function sendCode({ router, user }: Slow) {
    await act(() => router.navigate('/entrar/codigo'))
    await user.type(screen.getByLabelText('Código'), '123456')
    await user.click(screen.getByRole('button', { name: 'Continuar' }))
  }

  it.each([
    ['entra', login],
    ['se cadastra', register],
    ['manda o código', sendCode],
  ])('quem %s antes da resposta: o pedido só sai depois dela, e a pessoa fica dentro', async (_, enter) => {
    const { jar, clear } = cookie()
    const app = await leaveSlowly(clear(done))
    await goOut(app)
    await enter(app)
    await pause()
    expect(jar.entries).toBe(0)
    await answer(app)
    await stayedIn(app)
    expect(jar.entries).toBe(1)
  })

  it('o Sair recusado confere a sessão antes de o login sair, sem um esperar o outro para sempre', async () => {
    const { jar, clear } = cookie()
    const app = await leaveSlowly(clear(unauthenticated))
    await goOut(app)
    await login(app)
    await pause()
    expect(jar.entries).toBe(0)
    await answer(app)
    await stayedIn(app)
    expect(app.logout.calls()).toBe(1)
  })

  it.each([
    ['com 503', () => HttpResponse.json({ title: 'x', status: 503, code: 'temporarily_unavailable' }, { status: 503 })],
    ['sem resposta', () => HttpResponse.error()],
  ])('o Sair que falha %s não prende o login', async (_, failure) => {
    const { jar } = cookie()
    const app = await leaveSlowly(failure)
    await goOut(app)
    await login(app)
    await pause()
    expect(jar.entries).toBe(0)
    await answer(app)
    await stayedIn(app)
  })

  it('o Sair que nunca responde segura o login só até o prazo do cliente', async () => {
    const { jar } = cookie()
    const app = await home()
    server.use(http.delete('*/v1/sessions/current', () => new Promise<never>(() => {})))
    // O próximo prazo pedido é o do DELETE: aqui ele vence quando o teste mandar.
    const deadline = new AbortController()
    vi.spyOn(AbortSignal, 'timeout').mockReturnValueOnce(deadline.signal)
    await app.user.click(screen.getByRole('button', { name: 'Sair' }))
    await act(() => app.router.navigate('/entrar'))
    await login(app)
    await pause()
    expect(jar.entries).toBe(0)
    await act(async () => deadline.abort())
    await h1('Visão geral')
    expect(jar.entries).toBe(1)
  })

  it('com o marcador de outra pessoa a saída não vale, e o botão volta a funcionar', async () => {
    const app = await leaveSlowly()
    localStorage.setItem('flowbank.user', bia.id)
    await answer(app)
    expect(screen.getByRole<HTMLButtonElement>('button', { name: 'Sair' }).disabled).toBe(false)
  })

  it('outra pessoa entrou em outra aba: a sessão e o marcador dela ficam', async () => {
    const app = await leaveSlowly(unauthenticated)
    await goOut(app)
    localStorage.setItem('flowbank.user', bia.id)
    server.use(http.get('*/v1/me', () => HttpResponse.json(bia)))
    await answer(app)
    expect(app.logout.calls()).toBe(1)
    expect(marker()).toBe(bia.id)
  })

  it('trocar de tela dentro da área protegida não perde a saída', async () => {
    const app = await leaveSlowly()
    await act(() => app.router.navigate('/carteiras'))
    await answer(app)
    await h1('Entrar')
    expect(marker()).toBeNull()
  })

  it('quem foi para uma tela sem sessão e voltou antes da resposta sai do mesmo jeito', async () => {
    const app = await leaveSlowly()
    await goOut(app)
    await act(() => app.router.navigate('/'))
    await screen.findByText(/Bruno Fictício/)
    await answer(app)
    await h1('Entrar')
    expect(marker()).toBeNull()
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('quem ficou fora também saiu: nada guardado, e a volta não fala em sessão encerrada', async () => {
    const app = await leaveSlowly()
    await goOut(app)
    await answer(app)
    expect(marker()).toBeNull()
    expect(app.client.getQueryCache().getAll()).toEqual([])
    app.unmount()
    server.use(problem('get', '/me', 401, 'unauthenticated'))
    open('/')
    await h1('Entrar')
    await pause()
    expect(screen.queryByRole('alert')).toBeNull()
  })
})
