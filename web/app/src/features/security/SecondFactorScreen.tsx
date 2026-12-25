import { Card, ProblemAlert, Question, TextField } from '@flowbank/shared/components'
import { formatDateTime } from '@flowbank/shared/format'
import { ApiProblem } from '@flowbank/shared/problem'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useNavigate } from 'react-router'
import { api } from '../../api'
import { meQuery } from '../../queries'
import { fieldsOf } from '../auth/problems'
import { QrCode } from './QrCode'

const unknownResult = (error: unknown) => error instanceof ApiProblem && (error.code === 'no_response' || error.status >= 500)

export function SecondFactorScreen() {
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const me = useQuery(meQuery).data
  const [password, setPassword] = useState('')
  const [currentCode, setCurrentCode] = useState('')
  const [code, setCode] = useState('')
  const [saved, setSaved] = useState(false)
  const replacing = me?.second_factor_enabled ?? false

  // gcTime 0: o segredo e os códigos só existem enquanto esta tela está aberta.
  const start = useMutation({
    mutationFn: async () =>
      (await api.POST('/me/second-factor', { body: { password, ...(replacing && { code: currentCode }) } })).data!,
    gcTime: 0,
    onSuccess: () => setPassword(''),
    // O código de quem está trocando é gasto mesmo quando o resto falha.
    onSettled: () => setCurrentCode(''),
  })
  const confirm = useMutation({
    mutationFn: async () => (await api.POST('/me/second-factor/confirm', { body: { code } })).data!,
    gcTime: 0,
    // Sem esperar o GET /me: os códigos aparecem assim que chegam.
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ['me'] }),
    onSettled: () => setCode(''),
  })

  const title = <title>Segundo fator · FlowBank</title>

  if (confirm.data)
    return (
      <>
        {title}
        <Question
          title="Guarde os códigos de recuperação"
          submitLabel="Concluir"
          busy={!saved}
          onSubmit={() => void navigate('/seguranca')}
        >
          <p>
            Eles aparecem só agora. Cada um vale uma vez, para entrar ou trocar de aparelho se você perder o seu. Anteriores deixam de valer.
          </p>
          <Card>
            <ul className="grid gap-2 font-mono text-lg sm:grid-cols-2">
              {confirm.data.recovery_codes.map((recovery) => (
                <li key={recovery}>{recovery}</li>
              ))}
            </ul>
          </Card>
          <label className="flex min-h-11 items-center gap-3 font-medium">
            <input type="checkbox" className="size-5 accent-brand" checked={saved} onChange={(event) => setSaved(event.target.checked)} />
            Guardei os códigos em um lugar seguro
          </label>
        </Question>
      </>
    )

  if (start.data)
    return (
      <>
        {title}
        <Question
          title="Leia o QR code"
          busy={confirm.isPending}
          onSubmit={() => confirm.mutate()}
          onBack={() => {
            start.reset()
            confirm.reset()
          }}
        >
          <ProblemAlert problem={confirm.error} />
          {unknownResult(confirm.error) && (
            <Card>
              O segundo fator pode ter sido ligado. Confira em Segurança: se aparecer ligado, gere novos códigos de recuperação.
            </Card>
          )}
          <p>Aponte o aplicativo autenticador para o desenho ou digite a chave.</p>
          <QrCode value={start.data.otpauth_uri} label="QR code do segundo fator" />
          <p className="break-all text-center font-mono text-lg">{start.data.secret.match(/.{1,4}/g)?.join(' ')}</p>
          <p className="text-sm text-muted">Vale até {formatDateTime(start.data.expires_at)}.</p>
          <TextField
            key="confirm"
            label="Código do aplicativo"
            inputMode="numeric"
            autoComplete="one-time-code"
            value={code}
            error={fieldsOf(confirm.error).code}
            onChange={(event) => setCode(event.target.value)}
          />
        </Question>
      </>
    )

  const fields = fieldsOf(start.error)
  return (
    <>
      {title}
      <Question title="Segundo fator" busy={start.isPending || !me} onSubmit={() => start.mutate()} onBack={() => void navigate('/seguranca')}>
        <ProblemAlert problem={start.error} />
        {replacing ? (
          <Card>
            Para trocar de aparelho ou gerar novos códigos, informe a senha e um código. <b>O código é gasto ao começar, mesmo que a troca não termine.</b>{' '}
            O aparelho antigo vale até o novo ser confirmado.
          </Card>
        ) : (
          <p>Além da senha, você passa a entrar com um código de um aplicativo autenticador. Comece confirmando a senha.</p>
        )}
        <TextField
          key="password"
          label="Sua senha"
          type="password"
          autoComplete="current-password"
          value={password}
          error={fields.password}
          onChange={(event) => setPassword(event.target.value)}
        />
        {replacing && (
          <TextField
            key="current-code"
            label="Código atual ou de recuperação"
            autoComplete="one-time-code"
            autoCapitalize="characters"
            spellCheck={false}
            value={currentCode}
            error={fields.code}
            onChange={(event) => setCurrentCode(event.target.value)}
          />
        )}
      </Question>
    </>
  )
}
