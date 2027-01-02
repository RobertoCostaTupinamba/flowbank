import { useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { createPortal } from 'react-dom'
import { ApiProblem } from '../problem'
import { Button } from './Button'
import { Dialog } from './Dialog'
import { fieldClass } from './TextField'

const UNKNOWN = 'Não sabemos se o código foi confirmado. Espere o próximo código do aplicativo e tente de novo.'

type Props = {
  open: boolean
  onSubmit: (code: string) => Promise<unknown>
  onSuccess: () => void
  onCancel: () => void
  onUnauthenticated: (problem: ApiProblem) => void
  inline?: boolean // desenha onde foi colocado, e não no body; nunca dentro de um <form>
}

// Confirmação por código. Não conhece rota nem operação, e nunca reenvia sozinho.
// O código fica só no estado deste componente.
export function StepUpDialog({ open, onSubmit, onSuccess, onCancel, onUnauthenticated, inline }: Props) {
  const id = useId()
  const input = useRef<HTMLInputElement>(null)
  const inFlight = useRef(false)
  const [code, setCode] = useState('')
  const [sending, setSending] = useState(false)
  const [message, setMessage] = useState('')
  const [invalid, setInvalid] = useState(false)
  const [wait, setWait] = useState(0)
  const ready = code.length === 6 && !sending && wait === 0

  useEffect(() => {
    if (wait === 0) return
    const timer = setTimeout(() => setWait(wait - 1), 1000)
    return () => clearTimeout(timer)
  }, [wait])

  function cancel() {
    if (inFlight.current) return
    setCode('')
    setMessage('')
    setInvalid(false)
    onCancel()
  }

  async function send(event: FormEvent) {
    event.preventDefault()
    // Pelo portal o submit do React ainda sobe até um <form> de fora, que é o da operação.
    event.stopPropagation()
    if (!ready || inFlight.current) return
    inFlight.current = true
    setSending(true)
    setMessage('')
    setInvalid(false)
    let failure: { error: unknown } | undefined
    try {
      await onSubmit(code)
    } catch (error) {
      failure = { error }
    }
    inFlight.current = false
    setSending(false)
    setCode('')
    if (!failure) return onSuccess()
    const problem = failure.error instanceof ApiProblem ? failure.error : null
    if (problem?.code === 'unauthenticated') return onUnauthenticated(problem)
    input.current?.focus()
    if (!problem || problem.code === 'no_response' || problem.status >= 500) return setMessage(UNKNOWN)
    setMessage(problem.message)
    // Só o que acusa o valor digitado; falha de rede e limite de tentativas não.
    setInvalid(problem.code === 'invalid_code' || problem.code === 'validation_failed')
    if (problem.status === 429) setWait(problem.retryAfter ?? 0)
  }

  const dialog = (
    <Dialog open={open} title="Confirme sua identidade" onClose={cancel} closeLabel="Cancelar" closeDisabled={sending}>
      <form onSubmit={send} className="flex flex-col gap-3">
        <label htmlFor={id} className="font-medium">
          Código de 6 dígitos
        </label>
        {/* Sem `name` e sem maxLength: não vai para o endereço, e colar "123 456" não é cortado. */}
        <input
          ref={input}
          id={id}
          type="text"
          inputMode="numeric"
          autoComplete="one-time-code"
          value={code}
          aria-invalid={invalid}
          aria-describedby={message ? `${id}-error` : undefined}
          readOnly={sending}
          onChange={(event) => setCode(event.target.value.replace(/\D/g, '').slice(0, 6))}
          className={`${fieldClass} text-center text-2xl tracking-widest`}
        />
        {message && (
          <p id={`${id}-error`} role="alert" className="text-sm text-red-700">
            {message}
          </p>
        )}
        {wait > 0 && <p className="text-sm">Espere {wait} s para tentar de novo.</p>}
        <Button type="submit" disabled={!ready}>
          Confirmar
        </Button>
      </form>
    </Dialog>
  )
  // No body: um <form> dentro de outro no HTML faz o navegador recarregar a página sem enviar nada.
  return inline ? dialog : createPortal(dialog, document.body)
}
