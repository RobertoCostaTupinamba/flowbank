// O que o resto da aplicação conta ao SessionGate, que é o único lugar que decide que a sessão acabou.
import { api } from '../../api'
import { noteRequest } from './idle'
import { codeOf } from './problems'

export type Signal =
  | 'unauthenticated' // um pedido voltou 401: conferir com um GET /me novo
  | 'response' // chegou um dado: conferir se o marcador ainda é da mesma pessoa
  | 'logout' // a pessoa saiu
  | 'drop' // outra aba trocou de usuário: sumir agora, quem chamou recarrega

// A pessoa tocou em "Sair" e a resposta está a caminho: um 401 agora não é a sessão que acabou sozinha.
export const leaving = { current: false }

// Quantas vezes alguém entrou nesta aba: a resposta de um pedido anterior não vale para a sessão nova.
export const entries = { current: 0 }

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
const finish = (request: Request) => {
  if (request.method !== 'GET') writing--
}
api.use({
  onRequest({ request }) {
    noteRequest()
    if (request.method !== 'GET') writing++
  },
  onResponse({ request, schemaPath }) {
    finish(request)
    // Só resposta de sucesso chega aqui. Cadastrar também já abre a sessão.
    if (request.method === 'POST' && (schemaPath === '/sessions' || schemaPath === '/users')) entries.current++
    if (!isMe(request, schemaPath)) signal('response')
  },
  onError({ request, schemaPath, error }) {
    finish(request)
    if (!isMe(request, schemaPath) && codeOf(error) === 'unauthenticated') signal('unauthenticated')
  },
})

// Uma escrita, desta aba ou de outra, pode trocar o token, e o GET /me que cruzou com ela leva o anterior:
// um 401 só prova o fim da sessão quando se repete, depois de as escritas daqui terminarem (o cliente corta em 15 s).
export async function currentUser() {
  try {
    return (await api.GET('/me')).data!
  } catch (error) {
    if (codeOf(error) !== 'unauthenticated') throw error
  }
  // A pausa vem antes da pergunta: confirmado o código, a tela reenvia a operação logo em seguida.
  do await new Promise((resolve) => setTimeout(resolve, 50))
  while (writing > 0)
  return (await api.GET('/me')).data!
}
