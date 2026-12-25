import { getSessionUser, setSessionUser } from '@flowbank/shared/session'

// Sem localStorage a volta do foco ainda confere o GET /me: não vale derrubar a tela.
export function rememberUser(userId: string | null) {
  try {
    setSessionUser(userId)
  } catch {
    // cheio ou bloqueado
  }
}

export function rememberedUser(): string | null {
  try {
    return getSessionUser()
  } catch {
    return null
  }
}

// A última sessão deste navegador acabou sem a pessoa tocar em "Sair". Fica guardado porque as outras abas
// saem recarregando, e só assim sabem o motivo. Não diz de quem era.
const EXPIRED_KEY = 'flowbank.expired'
export function noteExpired(expired: boolean) {
  try {
    if (expired) localStorage.setItem(EXPIRED_KEY, '1')
    else localStorage.removeItem(EXPIRED_KEY)
  } catch {
    // cheio ou bloqueado
  }
}

export function hasExpired(): boolean {
  try {
    return localStorage.getItem(EXPIRED_KEY) !== null
  } catch {
    return false
  }
}
