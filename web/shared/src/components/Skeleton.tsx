export function Skeleton({ lines = 3 }: { lines?: number }) {
  return (
    <div role="status" aria-label="Carregando" className="flex flex-col gap-3">
      {Array.from({ length: lines }, (_, i) => (
        <div key={i} className="h-5 rounded-full bg-brand-soft motion-safe:animate-pulse" />
      ))}
    </div>
  )
}
