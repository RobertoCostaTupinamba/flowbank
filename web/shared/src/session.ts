// O cookie de sessão vale para todas as abas. Ao entrar ou sair, a aplicação do cliente grava o id
// do usuário; as outras abas recebem o evento `storage`. A do administrador não guarda nada.
const USER_KEY = 'flowbank.user'

export function setSessionUser(userId: string | null): void {
  if (userId === null) localStorage.removeItem(USER_KEY)
  else localStorage.setItem(USER_KEY, userId)
}

export const getSessionUser = (): string | null => localStorage.getItem(USER_KEY)

export function watchSessionUser(onChange: () => void): () => void {
  const listener = (event: StorageEvent) => {
    if (event.key === USER_KEY || event.key === null) onChange()
  }
  window.addEventListener('storage', listener)
  return () => window.removeEventListener('storage', listener)
}
