// Telas sem saída própria: endereço que não existe e falha ao desenhar.
import { useContext } from 'react'
import { Link } from 'react-router'
import { focusRing } from './Button'
import { TitleSuffix } from './TitleSuffix'

const backLink = `mt-4 inline-block rounded-sm text-brand underline ${focusRing}`

export function NotFoundScreen() {
  const suffix = useContext(TitleSuffix)
  return (
    <>
      <title>{`Página não encontrada · ${suffix}`}</title>
      <h1 className="text-2xl font-bold">Página não encontrada</h1>
      <Link to="/" className={backLink}>
        Voltar ao início
      </Link>
    </>
  )
}

// errorElement substitui o layout inteiro. O link recarrega a página, o que descarta o estado quebrado.
export function ErrorScreen({ titleSuffix = 'FlowBank' }: { titleSuffix?: string }) {
  return (
    <main className="mx-auto max-w-3xl px-5 py-8">
      <title>{`Algo deu errado · ${titleSuffix}`}</title>
      <h1 className="text-2xl font-bold">Algo deu errado</h1>
      <p role="alert" className="mt-4">
        Não foi possível mostrar esta tela. Se você acabou de enviar uma operação, confira antes de repetir.
      </p>
      <a href="/" className={backLink}>
        Voltar ao início
      </a>
    </main>
  )
}
