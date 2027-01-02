import { useAttempt } from '@flowbank/shared/useAttempt'
import type { ReactNode } from 'react'

// Envio de um ato que pode exigir o código de confirmação.
export function useAct<T>({ send, onSuccess }: { send: () => Promise<T>; onSuccess: (data: T) => void }): {
  run: () => void // envia; se faltar código, pede e envia de novo
  busy: boolean
  error: unknown // nunca é step_up_required
  reset: () => void
  dialog: ReactNode // quem usa desenha na tela
} {
  const attempt = useAttempt({ send, onSuccess })
  return { run: attempt.mutate, busy: attempt.isPending, error: attempt.error, reset: attempt.reset, dialog: null }
}
