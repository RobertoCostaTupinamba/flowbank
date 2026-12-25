// Operações sem resultado desta pessoa, entre o cabeçalho e o conteúdo das telas com sessão.
import { useQuery } from '@tanstack/react-query'
import { useLayoutEffect, useState, useSyncExternalStore } from 'react'
import { meQuery } from '../queries'
import { Operation } from './Operation'
import { endSession } from './session'
import { isClaimed, listPending, snapshot, subscribe, type Pending } from './store'

export function PendingNotice() {
  const { data: me } = useQuery(meQuery)
  return me ? <PendingList key={me.id} userId={me.id} /> : null
}

function PendingList({ userId }: { userId: string }) {
  useSyncExternalStore(subscribe, () => snapshot(userId))
  // O aviso acompanha toda a área protegida: se ele sai da tela, a sessão desta pessoa acabou.
  useLayoutEffect(() => endSession, [])
  // O resultado apaga a pendência do armazenamento, mas fica na tela até a pessoa fechar.
  const [seen, setSeen] = useState<Pending[]>([])
  const fresh = listPending(userId).filter((p) => !isClaimed(p.key) && !seen.some((s) => s.key === p.key))
  if (fresh.length > 0) setSeen([...seen, ...fresh])
  const shown = seen.filter((p) => !isClaimed(p.key))
  if (shown.length === 0) return null
  // Largura do conteúdo que vem logo abaixo: várias telas usam a coluna estreita, max-w-md.
  return (
    <section
      aria-label="Operações pendentes"
      className="mx-auto mb-6 flex flex-col gap-3 [&:has(+.max-w-md)]:max-w-md"
    >
      {shown.map((pending) => (
        <div key={pending.key} className="rounded-2xl border-2 border-brand p-4">
          <Operation
            userId={userId}
            pending={pending}
            start="check"
            closeLabel="Fechar aviso"
            onClose={() => setSeen((list) => list.filter((p) => p.key !== pending.key))}
          />
        </div>
      ))}
    </section>
  )
}
