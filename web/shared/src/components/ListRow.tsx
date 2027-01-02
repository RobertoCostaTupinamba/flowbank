import type { ReactNode } from 'react'
import { Link } from 'react-router'
import { focusRing } from './Button'

const row = 'flex min-h-14 items-center justify-between gap-3 py-3'

// Item de uma <ul className="divide-y divide-brand-soft">. Com `to`, a linha inteira é o link.
export function ListRow({
  to,
  state,
  title,
  detail,
  end,
}: {
  to?: string
  state?: unknown // vai para o histórico junto com o link
  title: ReactNode
  detail?: ReactNode
  end?: ReactNode
}) {
  const content = (
    <>
      <span className="min-w-0 break-words">
        <span className="block font-medium">{title}</span>
        {detail && <span className="block text-sm text-muted">{detail}</span>}
      </span>
      {end && <span className="shrink-0 text-right">{end}</span>}
    </>
  )
  return (
    <li>
      {to ? (
        <Link to={to} state={state} className={`${row} rounded-md hover:bg-brand-soft ${focusRing}`}>
          {content}
        </Link>
      ) : (
        <div className={row}>{content}</div>
      )}
    </li>
  )
}
