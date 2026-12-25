// A sessão em que um pedido começou. Sair, expirar ou trocar de pessoa encerra a anterior para sempre,
// mesmo que a mesma pessoa entre de novo: o que ficou em curso não repete nem apaga nada.
import { ApiProblem } from '@flowbank/shared/problem'
import { watchSessionUser } from '@flowbank/shared/session'
import { currentUser } from '../features/auth/session'

let session = 0
export const currentSession = () => session
// Chamada quando a área protegida sai da tela; o evento cobre a troca feita em outra aba.
export const endSession = () => void session++
watchSessionUser(endSession)

// Diz, a qualquer momento, se ainda vale a sessão de agora. O marcador é o de shared/session.ts.
export function openSession(userId: string): () => boolean {
  const mine = session
  return () => mine === session && localStorage.getItem('flowbank.user') === userId
}

export const sessionEnded = () => new ApiProblem({ code: 'unauthenticated', status: 401, title: 'Sua sessão terminou.' })

// Antes de concluir sem o registro na mão: o cookie pode ter mudado sem o marcador ainda saber.
export async function confirmOwner(userId: string, alive: () => boolean): Promise<void> {
  let id: string | undefined
  try {
    id = (await currentUser()).id
  } catch (error) {
    if (error instanceof ApiProblem && error.code === 'unauthenticated') throw error
    // Uma recusa do /me não é a do pedido: o resultado dele fica desconhecido.
    throw new ApiProblem({ code: 'no_response', status: 0, title: 'Não conseguimos conferir sua sessão.' })
  }
  if (id !== userId || !alive()) throw sessionEnded()
}
