import { Button, Card, Dialog, focusRing, ProblemAlert, StepUpDialog, TextField } from '@flowbank/shared/components'
import { formatDateTime } from '@flowbank/shared/format'
import { formatCents } from '@flowbank/shared/money'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { Link } from 'react-router'
import { api } from '../../api'
import { meQuery } from '../../queries'
import { codeOf, fieldsOf, wrongPassword } from '../auth/problems'
import { useAttempt } from '../auth/useAttempt'

const linkClass = `inline-flex min-h-11 items-center rounded-sm font-semibold text-brand underline ${focusRing}`
const Done = ({ children }: { children: string }) => (
  <p role="status" className="font-medium text-money-in">
    {children}
  </p>
)

export function SecurityScreen() {
  const queryClient = useQueryClient()
  const me = useQuery(meQuery).data
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')
  const [asking, setAsking] = useState(false)
  // A operação que o servidor recusou por falta de código recente, para reenviar depois dele.
  const [retry, setRetry] = useState<() => void>()
  const needsCode = (error: unknown, again: () => void) => {
    if (codeOf(error) === 'step_up_required') setRetry(() => again)
  }
  // Com o código pedido, a tentativa ainda não terminou: as senhas esperam por ele.
  const forget = () => {
    setCurrent('')
    setNext('')
  }

  const password = useAttempt({
    send: () => api.PUT('/me/password', { body: { current_password: current, new_password: next } }),
    onSettled: (error) => {
      if (codeOf(error) !== 'step_up_required') forget()
    },
    onError: (error) => needsCode(error, () => password.mutate()),
  })
  const others = useMutation({ mutationFn: () => api.DELETE('/sessions/others') })
  const disable = useMutation({
    mutationFn: () => api.DELETE('/me/second-factor'),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ['me'] }),
    onError: (error) => needsCode(error, () => disable.mutate()),
  })
  const fields = fieldsOf(password.error)
  const trustedAt = me?.second_factor_trusted_at

  return (
    <div className="mx-auto flex max-w-md flex-col gap-10">
      <title>Segurança · FlowBank</title>
      <h1 className="text-2xl font-bold">Segurança</h1>

      <section className="flex flex-col items-start gap-3">
        <h2 className="text-lg font-bold">Segundo fator</h2>
        {disable.isSuccess && <Done>Segundo fator desligado.</Done>}
        <ProblemAlert problem={disable.error} />
        {me?.second_factor_enabled ? (
          <>
            <p>Ligado. Restam {me.recovery_codes_left} códigos de recuperação.</p>
            {trustedAt && new Date(trustedAt) > new Date() && (
              <Card>
                Transferências acima de {formatCents(me.step_up_above_cents)} por dia liberadas a partir de {formatDateTime(trustedAt)}.
              </Card>
            )}
            <Link to="/seguranca/segundo-fator" className={linkClass}>
              Trocar de aparelho ou gerar novos códigos
            </Link>
            <Button variant="secondary" disabled={disable.isPending} onClick={() => setAsking(true)}>
              Desligar o segundo fator
            </Button>
          </>
        ) : (
          me && (
            <>
              <p>
                Desligado. Sem ele, você transfere até {formatCents(me.step_up_above_cents)} por dia.
              </p>
              <Link to="/seguranca/segundo-fator" className={linkClass}>
                Ligar o segundo fator
              </Link>
            </>
          )
        )}
      </section>

      <form
        noValidate
        className="flex flex-col gap-3"
        onSubmit={(event) => {
          event.preventDefault()
          if (!password.isPending) password.mutate()
        }}
      >
        <h2 className="text-lg font-bold">Trocar a senha</h2>
        {password.isSuccess && <Done>Senha trocada. As outras sessões foram encerradas.</Done>}
        <ProblemAlert problem={wrongPassword(password.error)} />
        <TextField
          label="Senha atual"
          type="password"
          autoComplete="current-password"
          value={current}
          error={fields.current_password}
          onChange={(event) => setCurrent(event.target.value)}
        />
        <TextField
          label="Senha nova"
          type="password"
          autoComplete="new-password"
          value={next}
          error={fields.new_password}
          onChange={(event) => setNext(event.target.value)}
        />
        <Button type="submit" disabled={password.isPending}>
          Trocar senha
        </Button>
      </form>

      <section className="flex flex-col items-start gap-3">
        <h2 className="text-lg font-bold">Sessões</h2>
        {others.isSuccess && <Done>As outras sessões foram encerradas.</Done>}
        <ProblemAlert problem={others.error} />
        <Button variant="secondary" disabled={others.isPending} onClick={() => others.mutate()}>
          Encerrar as outras sessões
        </Button>
      </section>

      <Dialog open={asking} title="Desligar o segundo fator?" onClose={() => setAsking(false)} closeLabel="Cancelar">
        <p className="mb-4">Sua conta passa a depender só da senha, e as outras sessões são encerradas.</p>
        <Button
          onClick={() => {
            setAsking(false)
            disable.mutate()
          }}
        >
          Desligar
        </Button>
      </Dialog>
      <StepUpDialog
        open={retry !== undefined}
        onSubmit={(code) => api.POST('/sessions/current/step-up', { body: { code } })}
        onSuccess={() => {
          setRetry(undefined)
          retry?.()
        }}
        onCancel={() => {
          setRetry(undefined)
          forget()
        }}
        // Quem decide se a sessão acabou é o SessionGate, que ouve o 401 direto do cliente da API.
        onUnauthenticated={() => {
          setRetry(undefined)
          forget()
        }}
      />
    </div>
  )
}
