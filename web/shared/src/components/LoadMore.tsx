import { Button } from './Button'

// Com useInfiniteQuery: hasMore={hasNextPage} loading={isFetchingNextPage} onLoadMore={fetchNextPage}.
export function LoadMore({ hasMore, loading, onLoadMore }: { hasMore: boolean; loading: boolean; onLoadMore: () => void }) {
  if (!hasMore) return null
  return (
    <Button variant="secondary" className="mt-4 w-full" disabled={loading} onClick={() => onLoadMore()}>
      {loading ? 'Carregando…' : 'Carregar mais'}
    </Button>
  )
}
