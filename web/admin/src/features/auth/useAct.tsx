import { StepUpDialog } from '@flowbank/shared/components'
import { codeOf } from '@flowbank/shared/problem'
import { useAttempt } from '@flowbank/shared/useAttempt'
import { useEffect, useRef, useState, type ReactNode, type SyntheticEvent } from 'react'
import { api } from '../../api'

const stop = (event: SyntheticEvent) => event.stopPropagation()
// Em objeto: os tipos do React só declaram estes dois no <dialog>, mas o evento sobe por qualquer elemento.
const keepInside = { onClose: stop, onCancel: stop }

// Envio de um ato que pode exigir o código de confirmação.
export function useAct<T>({ send, onSuccess }: { send: () => Promise<T>; onSuccess: (data: T) => void }): {
  run: () => void // envia; se faltar código, pede e envia de novo
  busy: boolean
  error: unknown // nunca é step_up_required
  reset: () => void
  // Quem usa desenha dentro do que o SessionGate esconde (fora dali ele fica à vista enquanto a sessão é
  // conferida) e fora de qualquer <form>.
  dialog: ReactNode
} {
  const [asking, setAsking] = useState(false)
  const mounted = useRef(true)
  useEffect(() => {
    mounted.current = true
    return () => void (mounted.current = false)
  }, [])
  const attempt = useAttempt({
    send,
    onSuccess,
    onError: (error) => {
      if (codeOf(error) === 'step_up_required') setAsking(true)
    },
  })
  // Quem envia fica desabilitado durante o envio e o navegador lhe tira o foco, antes de o diálogo do código
  // abrir: ao fechar, ele não teria para onde voltar.
  const sender = useRef<HTMLElement | null>(null)
  useEffect(() => {
    if (!asking && !attempt.isPending) sender.current?.focus()
  }, [asking, attempt.isPending])
  const close = () => setAsking(false)
  return {
    run: () => {
      sender.current = document.activeElement as HTMLElement | null
      attempt.mutate()
    },
    busy: attempt.isPending,
    error: codeOf(attempt.error) === 'step_up_required' ? null : attempt.error,
    reset: attempt.reset,
    dialog: (
      // O React leva `close` e `cancel` até um <Dialog> de fora, que fecharia junto.
      <div className="contents" {...keepInside}>
        <StepUpDialog
          inline
          open={asking}
          onSubmit={(code) => api.POST('/sessions/current/step-up', { body: { code } })}
          // Um reenvio por confirmação: se o servidor pedir o código de novo, a pessoa é perguntada de novo.
          onSuccess={() => {
            close()
            // A tela pode ter saído enquanto o código era conferido: sem ela, o ato não é mais pedido.
            if (mounted.current) attempt.mutate()
          }}
          onCancel={close}
          // Quem encerra sessão é o SessionGate.
          onUnauthenticated={close}
        />
      </div>
    ),
  }
}
