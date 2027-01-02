import { Button, Card, Dialog, ProblemAlert, Question, TextField } from '@flowbank/shared/components'
import { formatDateTime } from '@flowbank/shared/format'
import { ApiProblem } from '@flowbank/shared/problem'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useBlocker, useNavigate } from 'react-router'
import { api } from '../../api'
import { meQuery } from '../../queries'
import { codeOf, fieldsOf, wrongPassword } from '../auth/problems'
import { useAttempt } from '@flowbank/shared/useAttempt'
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

  // O segredo e os códigos só existem no estado desta tela.
  const start = useAttempt({
    send: async () => (await api.POST('/me/second-factor', { body: { password, ...(replacing && { code: currentCode }) } })).data!,
    // O código de quem está trocando é gasto mesmo quando o resto falha.
    onSettled: () => {
      setPassword('')
      setCurrentCode('')
    },
  })
  const confirm = useAttempt({
    send: async () => (await api.POST('/me/second-factor/confirm', { body: { code } })).data!,
    // Sem esperar o GET /me: os códigos aparecem assim que chegam.
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ['me'] }),
    onSettled: () => setCode(''),
  })

  // Sair agora perderia a única cópia dos códigos. Expirar, sair e trocar de conta desmontam a tela e não perguntam.
  const unsaved = confirm.isPending || (confirm.data !== undefined && !saved)
  const blocker = useBlocker(({ currentLocation, nextLocation }) => unsaved && currentLocation.pathname !== nextLocation.pathname)
  const restart = () => {
    start.reset()
    confirm.reset()
  }

  const title = (
    <>
      <title>Segundo fator · FlowBank</title>
      <Dialog open={blocker.state === 'blocked'} title="Sair sem guardar os códigos?" onClose={() => blocker.reset?.()} closeLabel="Ficar">
        <p className="mb-4">Os códigos de recuperação aparecem uma vez só. Se sair agora, eles se perdem.</p>
        <Button variant="secondary" onClick={() => blocker.proceed?.()}>
          Sair sem guardar
        </Button>
      </Dialog>
    </>
  )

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
            Eles aparecem só agora. Cada um vale uma vez, para entrar ou trocar de aparelho se você perder o seu. Anteriores deixam de
            valer.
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
          onBack={confirm.isPending ? undefined : restart}
        >
          <ProblemAlert problem={confirm.error} />
          {unknownResult(confirm.error) && (
            <Card>O segundo fator pode ter sido ligado. Confira em Segurança: se aparecer ligado, gere novos códigos de recuperação.</Card>
          )}
          <p>Aponte o aplicativo autenticador para o desenho ou digite a chave.</p>
          <QrCode value={start.data.otpauth_uri} label="QR code do segundo fator" />
          <p className="text-center font-mono text-lg">{start.data.secret.match(/.{1,4}/g)?.join(' ')}</p>
          <p className="text-sm text-muted">Vale até {formatDateTime(start.data.expires_at)}.</p>
          {codeOf(confirm.error) === 'invalid_code' && (
            <Card className="flex flex-col items-start gap-2">
              <p>Se o prazo venceu, nenhum código serve para esta chave: comece de novo para gerar outra.</p>
              <Button variant="secondary" onClick={restart}>
                Recomeçar
              </Button>
            </Card>
          )}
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
      <Question
        title="Segundo fator"
        busy={start.isPending || !me}
        onSubmit={() => start.mutate()}
        onBack={() => void navigate('/seguranca')}
      >
        <ProblemAlert problem={wrongPassword(start.error)} />
        {replacing ? (
          <Card>
            Para trocar de aparelho ou gerar novos códigos, informe a senha e um código.{' '}
            <b>O código é gasto ao começar, mesmo que a troca não termine.</b> O aparelho antigo vale até o novo ser confirmado.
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
