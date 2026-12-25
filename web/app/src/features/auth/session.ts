// O que o resto da aplicação conta ao SessionGate, que é o único lugar que decide que a sessão acabou.
import { api } from '../../api'
import { codeOf } from './problems'

export type Signal =
  | 'unauthenticated' // um pedido voltou 401: conferir com um GET /me novo
  | 'response' // chegou um dado: conferir se o marcador ainda é da mesma pessoa
  | 'logout' // a pessoa saiu
  | 'drop' // outra aba trocou de usuário: sumir agora, quem chamou recarrega

const listeners = new Set<(signal: Signal) => void>()
export const signal = (value: Signal) => listeners.forEach((listener) => listener(value))
export function onSignal(listener: (signal: Signal) => void) {
  listeners.add(listener)
  return () => void listeners.delete(listener)
}

// No cliente da API, e não no cache de consultas: pega também as chamadas diretas, como a do diálogo do código.
// GET /me fica de fora: é a própria conferência.
const isMe = (request: Request, schemaPath: string) => request.method === 'GET' && schemaPath === '/me'
api.use({
  onResponse({ request, schemaPath }) {
    if (!isMe(request, schemaPath)) signal('response')
  },
  onError({ request, schemaPath, error }) {
    if (!isMe(request, schemaPath) && codeOf(error) === 'unauthenticated') signal('unauthenticated')
  },
})
