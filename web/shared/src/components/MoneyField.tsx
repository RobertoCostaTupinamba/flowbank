import { useId, useState, type ComponentProps } from 'react'
import { parseCents } from '../money'
import { focusRing } from './Button'

type Props = Omit<ComponentProps<'input'>, 'onChange' | 'value' | 'type'> & {
  label: string
  value: string
  onChange: (text: string, cents: number | null) => void
  error?: string
}

// O texto é de quem digita; os centavos (ou null) saem junto, para a tela decidir se pode enviar.
export function MoneyField({ label, value, onChange, error, onBlur, 'aria-describedby': describedBy, ...props }: Props) {
  const id = useId()
  const [left, setLeft] = useState(false)
  const invalid = left && value.trim() !== '' && parseCents(value) === null
  const message = error ?? (invalid ? 'Digite um valor como 1.234,56, até 1.000.000,00.' : undefined)
  return (
    <div className="flex flex-col gap-1">
      <label htmlFor={id} className="font-medium">
        {label}
      </label>
      <div className="flex items-center gap-2">
        <span aria-hidden="true" className="text-2xl font-bold">
          R$
        </span>
        <input
          {...props}
          id={id}
          type="text"
          inputMode="decimal"
          autoComplete="off"
          value={value}
          aria-invalid={message !== undefined}
          aria-describedby={[describedBy, message && `${id}-error`].filter(Boolean).join(' ') || undefined}
          className={`min-h-14 w-full min-w-0 border-b-2 border-brand bg-white text-3xl font-bold aria-invalid:border-red-700 ${focusRing}`}
          onChange={(event) => onChange(event.target.value, parseCents(event.target.value))}
          onBlur={(event) => {
            setLeft(true)
            onBlur?.(event)
          }}
        />
      </div>
      {message && (
        <p id={`${id}-error`} role="alert" className="text-sm text-red-700">
          {message}
        </p>
      )}
    </div>
  )
}
