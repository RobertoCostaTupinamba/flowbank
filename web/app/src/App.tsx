import { watchSessionUser } from '@flowbank/shared/session'
import { focusManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { useEffect } from 'react'
import { createBrowserRouter } from 'react-router'
import { RouterProvider } from 'react-router/dom'
import { signal } from './features/auth/session'
import { routes } from './routes'

// Só consulta com `live` (queries.ts) se atualiza sozinha: a de destinatário conta tentativas no servidor.
export const queryClient = new QueryClient({
  defaultOptions: { queries: { retry: false, refetchOnWindowFocus: false, refetchOnReconnect: false } },
})
// O TanStack Query só ouve a aba; outra janela por cima não a oculta. A volta da aba dispara os dois
// eventos, com tempo para a primeira resposta chegar entre eles: só o primeiro conta, até sair de novo.
focusManager.setEventListener((onFocus) => {
  let returned = false
  const listener = (event: Event) => {
    if (event.type === 'blur' || document.visibilityState === 'hidden') returned = false
    else if (!returned) {
      returned = true
      onFocus()
    }
  }
  const events = ['focus', 'blur', 'visibilitychange']
  events.forEach((event) => window.addEventListener(event, listener))
  return () => events.forEach((event) => window.removeEventListener(event, listener))
})
const router = createBrowserRouter(routes)
const reloadPage = () => window.location.reload()

export function App({ reload = reloadPage }: { reload?: () => void }) {
  // Outra aba entrou ou saiu: a área protegida some na hora, e recarregar descarta o que era do usuário anterior.
  useEffect(
    () =>
      watchSessionUser(() => {
        signal('drop')
        reload()
      }),
    [reload],
  )
  return (
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
}
