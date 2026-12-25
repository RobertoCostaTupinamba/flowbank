import { Link } from 'react-router'
import { focusRing } from './Button'

const icons = {
  transfer: 'M5 12h14M13 6l6 6-6 6',
  deposit: 'M12 5v14M6 13l6 6 6-6',
  statement: 'M6 3h12v18l-3-2-3 2-3-2-3 2zM9 8h6M9 12h6',
  wallets: 'M3 7h15a3 3 0 013 3v7a3 3 0 01-3 3H3zM3 7l12-4v4M16 13.5h1',
}

// Atalho redondo. A tela põe vários lado a lado: <div className="grid grid-cols-4 gap-2">.
export function QuickAction({ to, icon, label }: { to: string; icon: keyof typeof icons; label: string }) {
  return (
    <Link to={to} className={`flex flex-col items-center gap-2 rounded-xl text-center text-sm font-semibold ${focusRing}`}>
      <span className="grid size-14 place-items-center rounded-full bg-brand-soft text-brand-dark">
        <svg
          aria-hidden="true"
          viewBox="0 0 24 24"
          className="size-6 fill-none stroke-current stroke-2"
          strokeLinecap="round"
          strokeLinejoin="round"
        >
          <path d={icons[icon]} />
        </svg>
      </span>
      {label}
    </Link>
  )
}
