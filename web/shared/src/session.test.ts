import { afterEach, describe, expect, it, vi } from 'vitest'
import { setSessionUser, watchSessionUser } from './session'

const KEY = 'flowbank.user'
const otherTab = (key: string | null) => window.dispatchEvent(new StorageEvent('storage', { key }))
afterEach(() => localStorage.clear())

describe('troca de usuário entre abas', () => {
  it('grava e apaga o id de quem entrou', () => {
    setSessionUser('u1')
    expect(localStorage.getItem(KEY)).toBe('u1')
    setSessionUser(null)
    expect(localStorage.getItem(KEY)).toBeNull()
  })

  it('avisa quando outra aba muda o usuário, e só então', () => {
    const onChange = vi.fn()
    const stop = watchSessionUser(onChange)
    otherTab('outra.chave')
    expect(onChange).not.toHaveBeenCalled()
    otherTab(KEY)
    otherTab(null) // localStorage.clear() em outra aba
    expect(onChange).toHaveBeenCalledTimes(2)
    stop()
    otherTab(KEY)
    expect(onChange).toHaveBeenCalledTimes(2)
  })
})
