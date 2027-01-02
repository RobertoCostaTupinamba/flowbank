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

let writing = 0
const finish = (request: Request) => {
  if (request.method !== 'GET') writing--
}
api.use({
  onRequest({ request }) {
    if (deadline.passed()) throw new DOMException('Sessão inativa.', 'AbortError')
    if (request.method !== 'GET') writing++
  },
  onResponse({ request }) {
    finish(request)
  },
  onError({ request, schemaPath, error }) {
    finish(request)
    // O 401 do próprio "Sair" é uma saída pedida, sem aviso de sessão encerrada.
    const leaving = request.method === 'DELETE' && schemaPath === '/sessions/current'
    // GET /me é a própria conferência.
    const checking = request.method === 'GET' && schemaPath === '/me'
    if (codeOf(error) === 'unauthenticated' && !leaving && !checking) signal('unauthenticated')
  },
})

// Confirmar o código troca o token da sessão, e o pedido que cruza com a troca leva o anterior: um 401 só
// prova o fim quando se repete, depois de as escritas em voo terminarem (o cliente corta em 15 s).
export async function currentUser() {
  try {
    return (await api.GET('/me')).data!
  } catch (error) {
    if (codeOf(error) !== 'unauthenticated') throw error
  }
  // A pausa vem antes da pergunta: confirmado o código, a tela reenvia o ato logo em seguida.
  do await new Promise((resolve) => setTimeout(resolve, 50))
  while (writing > 0)
  return (await api.GET('/me')).data!
}
