import { focusRing } from '@flowbank/shared/components'
import { useId } from 'react'

type Option = { id: string; label: string; detail?: string; disabled?: boolean }

export function Choices({
  legend,
  options,
  value,
  onChange,
  error,
}: {
  legend: string
  options: Option[]
  value: string
  onChange: (id: string) => void
  error?: string
}) {
  const name = useId()
  return (
    <fieldset className="flex flex-col gap-2" aria-describedby={error ? `${name}-error` : undefined}>
      <legend className="sr-only">{legend}</legend>
      {options.map((option) => (
        <label
          key={option.id}
          className="flex min-h-14 cursor-pointer items-center gap-3 rounded-2xl border border-muted px-4 py-2 has-checked:border-brand has-checked:bg-brand-soft has-disabled:cursor-not-allowed has-disabled:text-muted"
        >
          <input
            type="radio"
            name={name}
            checked={value === option.id}
            disabled={option.disabled}
            onChange={() => onChange(option.id)}
            className={`size-5 accent-brand ${focusRing}`}
          />
          <span className="min-w-0 break-words">
            <span className="block font-medium">{option.label}</span>
            {option.detail && <span className="block text-sm text-muted">{option.detail}</span>}
          </span>
        </label>
      ))}
      {error && (
        <p id={`${name}-error`} role="alert" className="text-sm text-red-700">
          {error}
        </p>
      )}
    </fieldset>
  )
}
