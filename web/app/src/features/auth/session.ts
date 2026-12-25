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
let writing = 0
let written = 0
const finish = (request: Request) => {
  if (request.method === 'GET') return
  writing--
  written++
}
api.use({
  onRequest({ request }) {
    if (request.method !== 'GET') writing++
  },
  onResponse({ request, schemaPath }) {
    finish(request)
    if (!isMe(request, schemaPath)) signal('response')
  },
  onError({ request, schemaPath, error }) {
    finish(request)
    if (!isMe(request, schemaPath) && codeOf(error) === 'unauthenticated') signal('unauthenticated')
  },
})

// Uma escrita pode trocar o token, e o GET /me que cruzou com ela leva o anterior: esse 401 não prova o
// fim da sessão. Vale o de mais um GET /me, depois de as escritas terminarem (o cliente corta em 15 s).
export async function currentUser() {
  const before = written
  try {
    return (await api.GET('/me')).data!
  } catch (error) {
    if (codeOf(error) !== 'unauthenticated' || (writing === 0 && written === before)) throw error
  }
  // A pausa vem antes da pergunta: confirmado o código, a tela reenvia a operação logo em seguida.
  do await new Promise((resolve) => setTimeout(resolve, 50))
  while (writing > 0)
  return (await api.GET('/me')).data!
}
