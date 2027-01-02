import { focusRing, ProblemAlert } from '@flowbank/shared/components'
import { ApiProblem } from '@flowbank/shared/problem'
import { useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { api } from '../../api'
import { codeOf } from './problems'
import { rememberedUser, rememberUser } from './rememberUser'
import { currentUser, leaving, signal } from './session'

const unauthenticated = (error: unknown) => {
  if (codeOf(error) !== 'unauthenticated') throw error
  return false
}

export function LogoutButton() {
  const queryClient = useQueryClient()
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState<unknown>(null)

  async function leave() {
    setBusy(true)
    setProblem(null)
    leaving.current = true
    const owner = rememberedUser()
    // Outra pessoa entrou em outra aba enquanto a resposta vinha: a saída era da sessão anterior.
    const replaced = () => ![owner, null].includes(rememberedUser())
    try {
      await api.DELETE('/sessions/current').catch(async (error: unknown) => {
        unauthenticated(error)
        // O token pode ter mudado no meio do caminho: se a sessão ainda vale, o DELETE é repetido.
        if ((await currentUser().then(() => true, unauthenticated)) && !replaced()) await api.DELETE('/sessions/current')
      })
    } catch (error) {
      // Só o DELETE repetido chega aqui com 401: se a sessão acabou mesmo, o SessionGate leva ao login.
      setProblem(
        codeOf(error) === 'unauthenticated'
          ? new ApiProblem({ code: 'unauthenticated', status: 401, title: 'Não foi possível sair. Tente de novo.' })
          : error,
      )
      setBusy(false)
      leaving.current = false
      return
    }
    leaving.current = false
    if (replaced()) return setBusy(false)
    signal('logout')
    // O botão pode ter saído da tela, e sem o SessionGate ninguém ouve o aviso: a limpeza não depende dele.
    queryClient.clear()
    rememberUser(null)
  }

  return (
    <>
      <button
        type="button"
        disabled={busy}
        onClick={() => void (leaving.done = Promise.allSettled([leaving.done, leave()]))}
        className={`min-h-11 rounded-full bg-brand-dark px-4 font-semibold ${focusRing}`}
      >
        Sair
      </button>
      {problem !== null && (
        <div className="fixed inset-x-4 top-20 z-10 mx-auto max-w-md">
          <ProblemAlert problem={problem} />
        </div>
      )}
    </>
  )
}
