import type { ReactNode } from 'react'

// Envolve todas as rotas com sessão. F1: GET /me ao voltar o foco, 401 leva ao login e setSessionUser.
export function SessionGate({ children }: { children: ReactNode }) {
  return children
}
