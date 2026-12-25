import type { ReactNode } from 'react'
import { Link } from 'react-router'
import { buttonBase, variants } from './Button'

// Nada para mostrar: diz o que falta e, com `action`, dá a saída.
export function EmptyState({
  title,
  children,
  action,
}: {
  title: string
  children?: ReactNode
  action?: { to: string; label: string }
}) {
  return (
    <div className="flex flex-col items-center gap-3 rounded-2xl bg-brand-soft px-4 py-8 text-center">
      <h2 className="text-lg font-bold">{title}</h2>
      {children && <p className="text-muted">{children}</p>}
      {action && (
        <Link to={action.to} className={`${buttonBase} ${variants.primary}`}>
          {action.label}
        </Link>
      )}
    </div>
  )
}
