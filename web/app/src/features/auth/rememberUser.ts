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
