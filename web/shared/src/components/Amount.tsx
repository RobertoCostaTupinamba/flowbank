import { formatCents } from '../money'

// Entrada e saída levam sinal, não só cor. Sem `direction` é saldo ou valor solto.
export function Amount({
  cents,
  direction,
  className = '',
}: {
  cents: number
  direction?: 'in' | 'out'
  className?: string
}) {
  const sign = direction === 'in' ? '+ ' : direction === 'out' ? '- ' : ''
  return (
    <span className={`whitespace-nowrap font-bold ${direction === 'in' ? 'text-money-in' : ''} ${className}`}>
      {sign + formatCents(direction ? Math.abs(cents) : cents)}
    </span>
  )
}
