import { Card, focusRing, ProblemAlert, Question, TextField } from '@flowbank/shared/components'
import { useQueryClient } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { Link, useLocation, useNavigate } from 'react-router'
import { api } from '../../api'
import { fieldsOf } from './problems'
import { useAttempt } from '@flowbank/shared/useAttempt'

export function LoginScreen() {
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const { state } = useLocation()
  // Só desta chegada: sai do histórico, para não reaparecer com o botão Voltar depois de entrar.
  const [expired] = useState(state === 'expired')
  useEffect(() => {
    if (expired) void navigate('/entrar', { replace: true })
  }, [expired, navigate])
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const login = useAttempt({
    onSettled: () => setPassword(''),
    send: async () => (await api.POST('/sessions', { body: { email, password } })).data!,
    onSuccess: ({ stage }) => {
      // Nada do que um usuário anterior viu pode sobrar. Quem grava o id do novo é o SessionGate.
      queryClient.clear()
      return navigate(stage === 'full' ? '/' : '/entrar/codigo')
    },
  })
  const fields = fieldsOf(login.error)
  return (
    <>
      <title>Entrar · FlowBank</title>
      <Question title="Entrar" submitLabel="Entrar" busy={login.isPending} onSubmit={() => login.mutate()}>
        <ProblemAlert problem={login.error} />
        {expired && !login.error && (
          <Card role="alert">Sua sessão terminou: passou do tempo ou foi encerrada em outro aparelho. Entre de novo para continuar.</Card>
        )}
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
      <p className="mx-auto mt-6 max-w-md text-center">
        Ainda não tem conta?{' '}
        <Link to="/cadastro" className={`rounded-sm font-semibold text-brand underline ${focusRing}`}>
          Criar conta
        </Link>
      </p>
    </>
  )
}
