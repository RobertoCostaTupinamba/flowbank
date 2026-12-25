import { watchSessionUser } from '@flowbank/shared/session'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { createBrowserRouter } from 'react-router'
import { RouterProvider } from 'react-router/dom'
import { routes } from './routes'
import './styles.css'

// Outra aba entrou ou saiu: recarregar descarta o que era do usuário anterior.
watchSessionUser(() => window.location.reload())

// Em desenvolvimento o MSW responde no lugar do backend. VITE_MOCKS=off usa o proxy.
if (import.meta.env.DEV && import.meta.env.VITE_MOCKS !== 'off') {
  const { worker } = await import('./mocks/browser')
  await worker.start({ onUnhandledFrame: 'bypass' })
}

const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
const router = createBrowserRouter(routes)

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  </StrictMode>,
)
