import { focusRing, ProblemAlert } from '@flowbank/shared/components'
import { useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useNavigate } from 'react-router'
import { api } from '../../api'
import { codeOf } from './problems'
import { rememberUser } from './rememberUser'

const unauthenticated = (error: unknown) => {
  if (codeOf(error) !== 'unauthenticated') throw error
  return false
}

export function LogoutButton() {
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState<unknown>(null)

  async function leave() {
    setBusy(true)
    setProblem(null)
    try {
      await api.DELETE('/sessions/current').catch(async (error: unknown) => {
        unauthenticated(error)
        // O token pode ter mudado no meio do caminho: se a sessão ainda vale, o DELETE é repetido.
        if (await api.GET('/me').then(() => true, unauthenticated)) await api.DELETE('/sessions/current')
      })
    } catch (error) {
      setProblem(error)
      setBusy(false)
      return
    }
    rememberUser(null)
    await navigate('/entrar')
    queryClient.clear()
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
