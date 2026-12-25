import { focusRing, ProblemAlert } from '@flowbank/shared/components'
import { ApiProblem } from '@flowbank/shared/problem'
import { useState } from 'react'
import { api } from '../../api'
import { codeOf } from './problems'
import { currentUser, leaving, signal } from './session'

const unauthenticated = (error: unknown) => {
  if (codeOf(error) !== 'unauthenticated') throw error
  return false
}

export function LogoutButton() {
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState<unknown>(null)

  async function leave() {
    setBusy(true)
    setProblem(null)
    leaving.current = true
    try {
      await api.DELETE('/sessions/current').catch(async (error: unknown) => {
        unauthenticated(error)
        // O token pode ter mudado no meio do caminho: se a sessão ainda vale, o DELETE é repetido.
        if (await currentUser().then(() => true, unauthenticated)) await api.DELETE('/sessions/current')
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
    signal('logout')
    leaving.current = false
  }

  return (
    <>
      <button
        type="button"
        disabled={busy}
        onClick={() => void leave()}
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
