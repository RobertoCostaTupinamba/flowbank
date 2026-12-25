import { formatDateTime } from '@flowbank/shared/format'
import { formatCents } from '@flowbank/shared/money'
import type { components } from '../../schema'

// Os dois tetos contam só o que vai para outras pessoas; entre carteiras próprias não há limite.
// `now` é a hora em que `me` chegou.
export function TodayLimit({ me, now }: { me: components['schemas']['Me']; now: number }) {
  const { second_factor_trusted_at: trustedAt, step_up_above_cents: ceiling } = me
  const trusted = trustedAt !== null && Date.parse(trustedAt) <= now
  const capped = !trusted && ceiling < me.daily_limit_cents
  const limit = capped ? ceiling : me.daily_limit_cents
  return (
    <div>
      <p>Limite de hoje para outras pessoas: ainda restam {formatCents(Math.max(0, limit - me.daily_used_cents))}</p>
      {capped && (
        <p className="text-sm text-muted">
          {trustedAt === null
            ? `Sem o segundo fator, o teto é ${formatCents(ceiling)} por dia.`
            : `Segundo fator recente: o teto é ${formatCents(ceiling)} por dia até ${formatDateTime(trustedAt)}.`}
        </p>
      )}
    </div>
  )
}
