import { focusRing, ProblemAlert } from '@flowbank/shared/components'
import { ApiProblem, codeOf } from '@flowbank/shared/problem'
import { useAttempt } from '@flowbank/shared/useAttempt'
import { api } from '../../api'
import { announceLogout, currentUser, leaving, signal, signedIn } from './session'

const unauthenticated = (error: unknown): false => {
  if (codeOf(error) !== 'unauthenticated') throw error
  return false
}

export function LogoutButton() {
  const leave = useAttempt({
    send: () => {
      const owner = signedIn.id
      // `false`: o cookie já é de quem entrou depois, e a saída vale só para esta janela.
      const sent = api.DELETE('/sessions/current').then(
        () => true,
        async (error: unknown) => {
          unauthenticated(error)
          // O token pode ter mudado no meio do caminho: se a sessão ainda vale, o DELETE é repetido.
          // Sem sessão já é ter saído.
          const session = await currentUser().catch(unauthenticated)
          if (!session) return true
          if (session.id !== owner) return false
          await api.DELETE('/sessions/current').catch((again: unknown) => {
            unauthenticated(again)
            throw new ApiProblem({ code: 'unauthenticated', status: 401, title: 'Não foi possível sair. Tente de novo.' })
          })
          return true
        },
      )
      leaving.done = Promise.allSettled([leaving.done, sent])
      return sent
    },
    onSuccess: (everywhere) => {
      signal('logout')
      if (everywhere) announceLogout()
    },
  })
  return (
    <>
      <button
        type="button"
        disabled={leave.isPending}
        onClick={leave.mutate}
        className={`min-h-11 rounded-full bg-brand-dark px-4 font-semibold ${focusRing}`}
      >
        Sair
      </button>
      {leave.error !== null && (
        <div className="fixed inset-x-4 top-20 z-10 mx-auto max-w-md">
          <ProblemAlert problem={leave.error} />
        </div>
      )}
    </>
  )
}
