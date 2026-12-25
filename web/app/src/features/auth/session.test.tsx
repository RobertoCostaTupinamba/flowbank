// Quando a sessão acaba ou troca, e o que pode aparecer enquanto isso não está decidido.
import { focusManager } from '@tanstack/react-query'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api } from '../../api'
import { me } from './mocks'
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
function held(method: 'get' | 'post', path: string, response: () => Response) {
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
async function home() {
  const app = open('/')
  await screen.findByText(/Bruno Fictício/)
  return app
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
    server.use(
      http.get('*/v1/dashboard', () => HttpResponse.json({ total_balance_cents: 999999, in_cents: 0, out_cents: 0, days: [] })),
    )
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
    expect(atReload[0]).not.toMatch(ANA)
    expect(queryClient.getQueryCache().getAll()).toEqual([])
  })
})

describe('401 que não prova o fim da sessão', () => {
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
