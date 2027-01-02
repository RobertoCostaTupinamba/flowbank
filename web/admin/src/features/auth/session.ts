// O que o cliente da API conta ao SessionGate, que é o único lugar que decide que a sessão acabou.
import { codeOf } from '@flowbank/shared/problem'
import { api } from '../../api'

export type Signal = 'unauthenticated' | 'logout'

const listeners = new Set<(signal: Signal) => void>()
export const signal = (value: Signal) => listeners.forEach((listener) => listener(value))
export function onSignal(listener: (signal: Signal) => void) {
  listeners.add(listener)
  return () => void listeners.delete(listener)
}

// O SessionGate diz aqui se o prazo de inatividade passou: depois dele, pedido nenhum renova a sessão.
export const deadline = { passed: () => false }

api.use({
  onRequest() {
    if (deadline.passed()) throw new DOMException('Sessão inativa.', 'AbortError')
  },
  onError({ request, schemaPath, error }) {
    // O 401 do próprio "Sair" é uma saída pedida, sem aviso de sessão encerrada.
    const leaving = request.method === 'DELETE' && schemaPath === '/sessions/current'
    if (codeOf(error) === 'unauthenticated' && !leaving) signal('unauthenticated')
  },
})
