import { Button, ProblemAlert, Skeleton } from '@flowbank/shared/components'
import { setSessionUser } from '@flowbank/shared/session'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Navigate } from 'react-router'
import { meQuery } from '../../queries'
import { codeOf } from './problems'

// Envolve todas as rotas com sessão: confere quem é (e de novo ao voltar o foco) e leva ao login em 401.
export function SessionGate({ children }: { children: ReactNode }) {
  const queryClient = useQueryClient()
  const me = useQuery(meQuery)
  const [expired, setExpired] = useState(false)
  const shownUser = useRef<string>(undefined)

  // Um 401 em qualquer consulta ou envio das telas com sessão, de qualquer frente, leva ao login.
  useEffect(() => {
    const check = (event: { type: string; action?: { type: string; error?: unknown } }) => {
      if (event.type === 'updated' && event.action?.type === 'error' && codeOf(event.action.error) === 'unauthenticated')
        setExpired(true)
    }
    const stopQueries = queryClient.getQueryCache().subscribe(check)
    const stopMutations = queryClient.getMutationCache().subscribe(check)
    return () => {
      stopQueries()
      stopMutations()
    }
  }, [queryClient])

  const userId = me.data?.id
  useEffect(() => {
    if (!userId) return
    // O evento de outra aba pode se perder: se o GET /me trouxe outra pessoa, nada do que está aqui serve.
    if (shownUser.current && shownUser.current !== userId) {
      queryClient.clear()
      window.location.reload()
      return
    }
    shownUser.current = userId
    setSessionUser(userId)
  }, [userId, queryClient])

  if (expired || codeOf(me.error) === 'unauthenticated') return <Navigate to="/entrar" replace />
  if (me.data) return children
  return (
    <main className="mx-auto max-w-3xl px-5 py-8">
      {me.error ? (
        <div className="flex flex-col items-start gap-4">
          <ProblemAlert problem={me.error} />
          <Button onClick={() => void me.refetch()}>Tentar de novo</Button>
        </div>
      ) : (
        <Skeleton />
      )}
    </main>
  )
}
