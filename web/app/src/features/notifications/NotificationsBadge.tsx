// Contador no cabeçalho. Aviso novo recarrega o resto, para o aviso nunca aparecer ao lado do saldo antigo.
import { focusRing } from '@flowbank/shared/components'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef } from 'react'
import { Link } from 'react-router'
import { api } from '../../api'
import { live } from '../../queries'

export function NotificationsBadge() {
  const client = useQueryClient()
  const { data } = useQuery({
    ...live,
    queryKey: ['notifications', 'latest'],
    queryFn: async ({ signal }) => (await api.GET('/notifications', { params: { query: { limit: 1 } }, signal })).data!,
  })
  const newest = data && (data.items[0]?.id ?? null)
  const shown = useRef<string | null>(undefined)
  useEffect(() => {
    if (newest === undefined) return
    if (shown.current !== undefined && newest !== null && newest !== shown.current)
      void client.invalidateQueries({ predicate: (query) => query.queryKey[1] !== 'latest' })
    shown.current = newest
  }, [client, newest])

  const unread = data?.unread_count ?? 0
  if (unread === 0) return null
  return (
    <Link
      to="/avisos"
      aria-label={unread === 1 ? '1 aviso não lido' : `${unread} avisos não lidos`}
      className={`inline-flex min-h-11 items-center whitespace-nowrap rounded-full bg-white px-4 font-bold text-brand-dark ${focusRing}`}
    >
      {unread === 1 ? '1 aviso' : `${unread} avisos`}
    </Link>
  )
}
