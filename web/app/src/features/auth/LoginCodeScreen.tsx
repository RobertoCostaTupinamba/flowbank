import { ProblemAlert, Question, TextField } from '@flowbank/shared/components'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useNavigate } from 'react-router'
import { api } from '../../api'
import { codeOf, fieldsOf } from './problems'

export function LoginCodeScreen() {
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const [code, setCode] = useState('')
  const send = useMutation({
    mutationFn: () => api.POST('/sessions/current/second-factor', { body: { code } }),
    onSuccess: () => {
      queryClient.clear()
      return navigate('/')
    },
    onError: (error) => {
      // A sessão pela metade acabou: recomeça pela senha.
      if (codeOf(error) === 'unauthenticated') return navigate('/entrar', { replace: true })
      setCode('')
    },
  })
  return (
    <>
      <title>Código de acesso · FlowBank</title>
      <Question title="Código de acesso" busy={send.isPending} onSubmit={() => send.mutate()} onBack={() => void navigate('/entrar')}>
        <ProblemAlert problem={send.error} />
        <p className="text-muted">Digite o código do aplicativo autenticador. Se perdeu o aparelho, use um código de recuperação.</p>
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
