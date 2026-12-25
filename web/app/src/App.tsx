import { watchSessionUser } from '@flowbank/shared/session'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { useEffect } from 'react'
import { createBrowserRouter } from 'react-router'
import { RouterProvider } from 'react-router/dom'
import { routes } from './routes'

const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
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
