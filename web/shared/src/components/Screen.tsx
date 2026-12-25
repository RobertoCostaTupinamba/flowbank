// Tela vazia: título e lugar marcado. A frente dona da pasta substitui.
export function Screen({ title }: { title: string }) {
  return (
    <>
      <title>{`${title} · FlowBank`}</title>
      <h1 className="text-2xl font-semibold">{title}</h1>
      <p className="mt-4 rounded-md border border-dashed border-slate-400 p-6 text-slate-600">Tela em construção.</p>
    </>
  )
}
