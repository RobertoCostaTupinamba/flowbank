// Lista paginada por cursor que se atualiza sozinha: histórico, extrato, depósitos e avisos.
import { LoadMore, ProblemAlert, Skeleton } from '@flowbank/shared/components'
import { useInfiniteQuery } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { live } from '../../queries'

type Page<T> = { items: T[]; next_cursor: string | null }

export function Pages<T>({
  queryKey,
  page,
  empty,
  row,
}: {
  queryKey: string[]
  page: (cursor: string | undefined, signal: AbortSignal) => Promise<Page<T>>
  empty: ReactNode
  row: (item: T) => ReactNode
}) {
  const query = useInfiniteQuery({
    ...live,
    queryKey,
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) => page(pageParam, signal),
    getNextPageParam: (last) => last.next_cursor ?? undefined,
  })
  const items = query.data?.pages.flatMap((p) => p.items)
  return (
    <>
      <ProblemAlert problem={query.error} />
      {!items && !query.error && <Skeleton />}
      {items?.length === 0 && empty}
      {items && items.length > 0 && <ul className="divide-y divide-brand-soft">{items.map(row)}</ul>}
      <LoadMore hasMore={query.hasNextPage} loading={query.isFetchingNextPage} onLoadMore={() => void query.fetchNextPage()} />
    </>
  )
}
