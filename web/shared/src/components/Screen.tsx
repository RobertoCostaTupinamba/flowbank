import { useContext } from 'react'
import { TitleSuffix } from './TitleSuffix'

// Tela vazia: título e lugar marcado. A frente dona da pasta substitui.
export function Screen({ title }: { title: string }) {
  const suffix = useContext(TitleSuffix)
  return (
    <>
      <title>{`${title} · ${suffix}`}</title>
      <h1 className="text-2xl font-bold">{title}</h1>
      <p className="mt-4 rounded-2xl bg-brand-soft p-6 text-muted">Tela em construção.</p>
    </>
  )
}
