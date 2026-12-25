import { useId, type ComponentProps } from 'react'
import { focusRing } from './Button'

export const fieldClass = `min-h-12 w-full min-w-0 rounded-xl border border-muted bg-white px-4 aria-invalid:border-red-700 ${focusRing}`

export function TextField({
  label,
  error,
  'aria-describedby': describedBy,
  ...props
}: ComponentProps<'input'> & { label: string; error?: string }) {
  const id = useId()
  return (
    <div className="flex flex-col gap-1">
      <label htmlFor={id} className="font-medium">
        {label}
      </label>
      <input
        {...props}
        id={id}
        aria-invalid={error !== undefined}
        aria-describedby={[describedBy, error && `${id}-error`].filter(Boolean).join(' ') || undefined}
        className={fieldClass}
      />
      {error && (
        <p id={`${id}-error`} role="alert" className="text-sm text-red-700">
          {error}
        </p>
      )}
    </div>
  )
}
