import { ProblemAlert, Question, TextField } from '@flowbank/shared/components'
import { useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useNavigate } from 'react-router'
import { api } from '../../api'
import { codeOf, fieldsOf } from './problems'
import { useAttempt } from '@flowbank/shared/useAttempt'

export function LoginCodeScreen() {
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const [code, setCode] = useState('')
  const send = useAttempt({
    onSettled: () => setCode(''),
    send: async () => {
      try {
        await api.POST('/sessions/current/second-factor', { body: { code } })
      } catch (error) {
        // Sessão já completa (Voltar ou outra aba) também recebe invalid_code; só ela responde ao GET /me.
        if (codeOf(error) !== 'invalid_code') throw error
        await api.GET('/me').catch(() => {
          throw error
        })
      }
    },
    onSuccess: () => {
      queryClient.clear()
      return navigate('/', { replace: true })
    },
    onError: (error) => {
      // A sessão pela metade acabou: recomeça pela senha.
      if (codeOf(error) === 'unauthenticated') return navigate('/entrar', { replace: true, state: 'expired' })
    },
  })
  return (
    <>
      <title>Código de acesso · FlowBank</title>
      <Question title="Código de acesso" busy={send.isPending} onSubmit={() => send.mutate()} onBack={() => void navigate('/entrar')}>
        <ProblemAlert problem={send.error} />
        <p className="text-muted">Digite o código do aplicativo autenticador. Se perdeu o aparelho, use um código de recuperação.</p>
        <p className="text-sm text-muted">
          Se este é o seu último código de recuperação, não o use aqui: sem outro você não consegue trocar de aparelho. Peça a dois
          administradores.
        </p>
        <TextField
          label="Código"
          autoComplete="one-time-code"
          autoCapitalize="characters"
          spellCheck={false}
          value={code}
          error={fieldsOf(send.error).code}
          onChange={(event) => setCode(event.target.value)}
        />
      </Question>
    </>
  )
}
