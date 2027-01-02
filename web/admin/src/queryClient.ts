import { QueryClient } from '@tanstack/react-query'

// Nada se refaz sozinho ao voltar à aba ou à rede: o pedido sairia antes de o SessionGate saber de quem é
// a sessão, e renovaria no servidor a de quem está parado.
export const createQueryClient = () =>
  new QueryClient({ defaultOptions: { queries: { retry: false, refetchOnWindowFocus: false, refetchOnReconnect: false } } })
