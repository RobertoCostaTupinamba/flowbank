import { setSessionUser } from '@flowbank/shared/session'

// Sem localStorage as outras abas ainda conferem o GET /me ao voltar o foco: não vale derrubar a tela.
export function rememberUser(userId: string | null) {
  try {
    setSessionUser(userId)
  } catch {
    // cheio ou bloqueado
  }
}
