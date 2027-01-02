import { focusRing, ProblemAlert } from '@flowbank/shared/components'
import { codeOf } from '@flowbank/shared/problem'
import { useAttempt } from '@flowbank/shared/useAttempt'
import { api } from '../../api'
import { signal } from './session'

export function LogoutButton() {
  const leave = useAttempt({
    send: () =>
      api.DELETE('/sessions/current').catch((error: unknown) => {
        // Sem sessão já é ter saído.
        if (codeOf(error) !== 'unauthenticated') throw error
      }),
    onSuccess: () => signal('logout'),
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
