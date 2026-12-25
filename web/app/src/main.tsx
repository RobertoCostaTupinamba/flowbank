import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { App } from './App'
import './styles.css'

// Em desenvolvimento o MSW responde no lugar do backend. VITE_MOCKS=off usa o proxy.
if (import.meta.env.DEV && import.meta.env.VITE_MOCKS !== 'off') {
  const { worker } = await import('./mocks/browser')
  await worker.start({ onUnhandledFrame: 'bypass' })
}

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <App />
  </StrictMode>,
)
