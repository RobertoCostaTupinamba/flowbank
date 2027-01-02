import { Card, ProblemAlert, Question, TextField } from '@flowbank/shared/components'
import { fieldsOf } from '@flowbank/shared/problem'
import { useAttempt } from '@flowbank/shared/useAttempt'
import { useQueryClient } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { useLocation, useNavigate } from 'react-router'
import { api } from '../../api'

export function LoginScreen() {
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const { state } = useLocation()
  // Só desta chegada: sai do histórico, para não reaparecer com o botão Voltar.
  const [expired] = useState(state === 'expired')
  useEffect(() => {
    if (expired) void navigate('/entrar', { replace: true })
  }, [expired, navigate])
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const login = useAttempt({
    onSettled: () => setPassword(''),
    send: () => api.POST('/sessions', { body: { email, password } }),
    onSuccess: () => {
      // Nada do que um usuário anterior viu pode sobrar.
      queryClient.clear()
      return navigate('/entrar/codigo')
    },
  })
  const fields = fieldsOf(login.error)
  return (
    <>
      <title>Entrar · Administração FlowBank</title>
      <Question title="Entrar" submitLabel="Entrar" busy={login.isPending} onSubmit={login.mutate}>
        <ProblemAlert problem={login.error} />
        {expired && !login.error && <Card role="alert">Sua sessão terminou. Entre de novo para continuar.</Card>}
        <TextField
          label="E-mail"
          type="email"
          autoComplete="username"
          value={email}
          error={fields.email}
          onChange={(event) => setEmail(event.target.value)}
        />
        <TextField
          label="Senha"
          type="password"
          autoComplete="current-password"
          value={password}
          error={fields.password}
          onChange={(event) => setPassword(event.target.value)}
        />
      </Question>
    </>
  )
}
