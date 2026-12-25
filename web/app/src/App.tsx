import { watchSessionUser } from '@flowbank/shared/session'
import { focusManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { useEffect } from 'react'
import { createBrowserRouter } from 'react-router'
import { RouterProvider } from 'react-router/dom'
import { routes } from './routes'

// Só consulta com `live` (queries.ts) se atualiza sozinha: a de destinatário conta tentativas no servidor.
export const queryClient = new QueryClient({
  defaultOptions: { queries: { retry: false, refetchOnWindowFocus: false, refetchOnReconnect: false } },
})
// O TanStack Query só ouve a aba; outra janela por cima não a oculta. Na volta da aba chegam os dois
// eventos, e a consulta já em andamento é reaproveitada.
focusManager.setEventListener((onFocus) => {
  const listener = () => onFocus()
  const events = ['focus', 'visibilitychange']
  events.forEach((event) => window.addEventListener(event, listener))
  return () => events.forEach((event) => window.removeEventListener(event, listener))
})
const router = createBrowserRouter(routes)
const reloadPage = () => window.location.reload()

export function App({ reload = reloadPage }: { reload?: () => void }) {
  // Outra aba entrou ou saiu: recarregar descarta o que era do usuário anterior.
  useEffect(() => watchSessionUser(reload), [reload])
  return (
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
}
