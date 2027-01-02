import { focusRing, ProblemAlert, Question, TextField } from '@flowbank/shared/components'
import { useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { api } from '../../api'
import { fieldsOf } from './problems'
import { useAttempt } from '@flowbank/shared/useAttempt'

export function RegisterScreen() {
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const [email, setEmail] = useState('')
  const [name, setName] = useState('')
  const [password, setPassword] = useState('')
  const register = useAttempt({
    onSettled: () => setPassword(''),
    send: () => api.POST('/users', { body: { email, display_name: name, password } }),
    onSuccess: () => {
      queryClient.clear()
      return navigate('/')
    },
  })
  const fields = fieldsOf(register.error)
  return (
    <>
      <title>Criar conta · FlowBank</title>
      <Question title="Criar conta" submitLabel="Criar conta" busy={register.isPending} onSubmit={() => register.mutate()}>
        <ProblemAlert problem={register.error} />
        <TextField
          label="E-mail"
          type="email"
          autoComplete="username"
          value={email}
          error={fields.email}
          onChange={(event) => setEmail(event.target.value)}
        />
        <TextField
          label="Seu nome"
          autoComplete="name"
          value={name}
          error={fields.display_name}
          onChange={(event) => setName(event.target.value)}
        />
        <TextField
          label="Senha"
          type="password"
          autoComplete="new-password"
          value={password}
          error={fields.password}
          onChange={(event) => setPassword(event.target.value)}
        />
        <p className="text-sm text-muted">De 12 a 128 caracteres. Não há recuperação de senha: guarde bem.</p>
      </Question>
      <p className="mx-auto mt-6 max-w-md text-center">
        Já tem conta?{' '}
        <Link to="/entrar" className={`rounded-sm font-semibold text-brand underline ${focusRing}`}>
          Entrar
        </Link>
      </p>
    </>
  )
}
