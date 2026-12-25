import { useEffect, useRef, type ReactNode } from 'react'
import { Button, focusRing } from './Button'

// Uma pergunta por tela. Enter envia; o envio não recarrega a página.
export function Question({
  title,
  children,
  submitLabel = 'Continuar',
  busy = false,
  onSubmit,
  onBack,
}: {
  title: string
  children: ReactNode
  submitLabel?: string
  busy?: boolean
  onSubmit: () => void
  onBack?: () => void
}) {
  const form = useRef<HTMLFormElement>(null)
  const heading = useRef<HTMLHeadingElement>(null)
  // Pergunta nova sem campo em foco: o foco vai ao título, para ela ser anunciada.
  useEffect(() => {
    const active = document.activeElement
    if (!form.current?.contains(active) || active?.tagName === 'BUTTON') heading.current?.focus()
  }, [title])
  return (
    <form
      ref={form}
      noValidate
      className="mx-auto flex max-w-md flex-col gap-4"
      onSubmit={(event) => {
        event.preventDefault()
        if (!busy) onSubmit()
      }}
    >
      {onBack && (
        <button
          type="button"
          onClick={onBack}
          className={`min-h-11 self-start rounded-md font-medium text-brand underline ${focusRing}`}
        >
          Voltar
        </button>
      )}
      <h1 ref={heading} tabIndex={-1} className="text-2xl font-bold outline-none">
        {title}
      </h1>
      {children}
      <Button type="submit" disabled={busy} className="mt-4">
        {submitLabel}
      </Button>
    </form>
  )
}
