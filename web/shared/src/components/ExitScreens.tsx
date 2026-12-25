// Telas sem saída própria: endereço que não existe e falha ao desenhar.
import { Link } from 'react-router'
import { focusRing } from './Button'

const backLink = `mt-4 inline-block rounded-sm text-blue-800 underline ${focusRing}`

export function NotFoundScreen() {
  return (
    <>
      <title>Página não encontrada · FlowBank</title>
      <h1 className="text-2xl font-semibold">Página não encontrada</h1>
      <Link to="/" className={backLink}>
        Voltar ao início
      </Link>
    </>
  )
}

// errorElement substitui o layout inteiro. O link recarrega a página, o que descarta o estado quebrado.
export function ErrorScreen() {
  return (
    <main className="mx-auto max-w-4xl px-4 py-6">
      <title>Algo deu errado · FlowBank</title>
      <h1 className="text-2xl font-semibold">Algo deu errado</h1>
      <p role="alert" className="mt-4">
        Não foi possível mostrar esta tela. Se você acabou de enviar uma operação, confira antes de repetir.
      </p>
      <a href="/" className={backLink}>
        Voltar ao início
      </a>
    </main>
  )
}
