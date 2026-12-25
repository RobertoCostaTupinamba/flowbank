import { useEffect, useId, useReducer, useRef, type ReactNode } from 'react'
import { Button } from './Button'

// <dialog> modal do navegador: foco preso e volta do foco sem código nosso.
// Quem decide fechar é a tela: Esc e o botão só chamam onClose.
export function Dialog({
  open,
  title,
  onClose,
  children,
  closeLabel = 'Fechar',
  closeDisabled = false,
}: {
  open: boolean
  title: string
  onClose: () => void
  children: ReactNode
  closeLabel?: string
  closeDisabled?: boolean
}) {
  const ref = useRef<HTMLDialogElement>(null)
  const titleId = useId()
  const [, resync] = useReducer((count: number) => count + 1, 0)
  // Sem dependências: o navegador pode fechar sozinho (segundo Esc) com `open` ainda verdadeiro.
  useEffect(() => {
    const dialog = ref.current
    if (!dialog || dialog.open === open) return
    if (open) dialog.showModal()
    else dialog.close()
  })
  return (
    <dialog
      ref={ref}
      aria-labelledby={titleId}
      onCancel={(event) => {
        // No segundo Esc o cancel não pode ser impedido e o close vem em seguida: onClose fica para lá.
        if (!event.cancelable) return
        event.preventDefault()
        onClose()
      }}
      onClose={() => {
        if (!open) return
        onClose()
        resync()
      }}
      className="m-auto w-[calc(100%-2rem)] max-w-md rounded-lg p-6 backdrop:bg-slate-900/50"
    >
      <h2 id={titleId} className="mb-4 text-lg font-semibold">
        {title}
      </h2>
      {children}
      <Button variant="secondary" className="mt-4" disabled={closeDisabled} onClick={onClose}>
        {closeLabel}
      </Button>
    </dialog>
  )
}
