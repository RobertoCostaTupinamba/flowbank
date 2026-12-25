// Uma operação com chave, do envio (ou da consulta) até o resultado. Usada pelos formulários e pelo aviso.
import { Button, Card, focusRing, ProblemAlert, StepUpDialog } from '@flowbank/shared/components'
import { formatDateTime } from '@flowbank/shared/format'
import { formatCents } from '@flowbank/shared/money'
import { ApiProblem } from '@flowbank/shared/problem'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useCallback, useEffect, useRef, useState } from 'react'
import { Link } from 'react-router'
import { api } from '../api'
import { meQuery } from '../queries'
import type { components } from '../schema'
import { rejectionText } from './labels'
import { isUnknown, lastSentAt, lookup, NotSaved, send, sending, type Result } from './send'
import { claim, removePending, type Pending } from './store'

// Lista vazia só é conclusiva 15 s depois do último envio.
const SETTLE_MS = 15_000

type State =
  | { step: 'sending' | 'checking' | 'stepUp' | 'needsCode' | 'notFound' | 'notSaved' | 'unauthenticated' }
  | { step: 'unknown'; problem?: ApiProblem }
  | { step: 'failed'; problem: ApiProblem }
  | { step: 'done'; result: Result }

const nouns = {
  transfer: { done: 'Transferência concluída', refused: 'Transferência recusada', of: 'Transferência' },
  deposit: { done: 'Pedido de depósito recebido', refused: 'Depósito recusado', of: 'Depósito' },
  reversal: { done: 'Pedido de estorno enviado', refused: 'Estorno recusado', of: 'Pedido de estorno' },
}
const kindOf = (p: Pending) => (p.route === '/transfers' ? 'transfer' : p.route === '/deposits' ? 'deposit' : 'reversal')
const link = `font-medium text-brand underline rounded-sm ${focusRing}`

export function Operation({
  userId,
  pending,
  start,
  own = false,
  closeLabel,
  onClose,
}: {
  userId: string
  pending: Pending
  start: 'send' | 'check'
  // Tela que criou a operação: o título vira o h1 e o aviso não a repete.
  own?: boolean
  closeLabel: string
  onClose: () => void
}) {
  const client = useQueryClient()
  const [state, setState] = useState<State>({ step: start === 'send' ? 'sending' : 'checking' })
  const timer = useRef<number>(undefined)
  const heading = useRef<HTMLHeadingElement>(null)

  const finish = useCallback(
    (next: State) => {
      setState(next)
      // Saldo, extrato, histórico, início e limite do dia mudaram.
      void client.invalidateQueries()
    },
    [client],
  )
  const submit = useCallback(async () => {
    setState({ step: 'sending' })
    try {
      finish({ step: 'done', result: await send(userId, pending) })
    } catch (error) {
      if (error instanceof NotSaved) return setState({ step: 'notSaved' })
      const problem = error instanceof ApiProblem ? error : undefined
      if (problem?.code === 'unauthenticated') setState({ step: 'unauthenticated' })
      else if (problem?.code === 'step_up_required') setState({ step: 'stepUp' })
      else if (!problem || isUnknown(problem) || problem.status === 429) setState({ step: 'unknown', problem })
      else finish({ step: 'failed', problem })
    }
  }, [finish, pending, userId])

  const check = useCallback(
    async function check() {
      window.clearTimeout(timer.current)
      setState({ step: 'checking' })
      try {
        const result = await lookup(pending)
        if (result) {
          removePending(userId, pending.key)
          return finish({ step: 'done', result })
        }
        const left = lastSentAt(userId, pending) + SETTLE_MS - Date.now()
        if (left > 0) timer.current = window.setTimeout(() => void check(), left)
        else setState({ step: 'notFound' })
      } catch (error) {
        const problem = error instanceof ApiProblem ? error : undefined
        setState(problem?.code === 'unauthenticated' ? { step: 'unauthenticated' } : { step: 'unknown', problem })
      }
    },
    [finish, pending, userId],
  )

  useEffect(() => {
    // Um envio desta chave ainda corre: acompanha em vez de consultar.
    void (start === 'send' || sending(pending.key) ? submit() : check())
    return () => window.clearTimeout(timer.current)
    // eslint-disable-next-line react-hooks/exhaustive-deps -- só na montagem: a chave não muda
  }, [])
  useEffect(() => (own ? claim(pending.key) : undefined), [own, pending.key])

  const noun = nouns[kindOf(pending)]
  const title = {
    sending: 'Enviando',
    checking: 'Verificando',
    stepUp: 'Falta confirmar sua identidade',
    needsCode: 'Falta confirmar sua identidade',
    notFound: 'Não encontramos esta operação',
    notSaved: 'Nada foi enviado agora',
    unauthenticated: 'Sua sessão terminou',
    unknown: 'Não sabemos se a operação foi concluída',
    failed: noun.refused,
    done: noun.done,
  }[state.step]
  const rejected = state.step === 'done' && 'status' in state.result && state.result.status === 'rejected'
  const shownTitle = rejected ? noun.refused : title
  useEffect(() => {
    if (own) heading.current?.focus()
  }, [own, shownTitle])

  const Title = own ? 'h1' : 'p'
  return (
    <div className="flex flex-col gap-3">
      <Title ref={heading} tabIndex={-1} className={`outline-none ${own ? 'text-2xl font-bold' : 'font-bold'}`}>
        {shownTitle}
      </Title>
      {'amount_cents' in pending.body && state.step !== 'done' && (
        <p className="text-muted">
          {noun.of} de {formatCents(pending.body.amount_cents)}
        </p>
      )}
      <div role="status">
        {state.step === 'sending' && 'Enviando o pedido…'}
        {state.step === 'checking' && 'Verificando se a operação foi concluída…'}
        {state.step === 'notFound' && 'Ela não foi registrada. Enviar de novo não cria uma segunda cobrança.'}
        {state.step === 'unauthenticated' && 'Entre de novo para conferir o que aconteceu.'}
      </div>
      {state.step === 'notSaved' && (
        <p role="alert" className="text-red-700">
          Não foi possível guardar o pedido neste navegador.
        </p>
      )}
      {state.step === 'unknown' && state.problem?.status === 429 && <ProblemAlert problem={state.problem} />}
      {state.step === 'failed' && <Refusal problem={state.problem} />}
      {state.step === 'done' && <Receipt kind={kindOf(pending)} result={state.result} />}
      {state.step === 'unauthenticated' && (
        <Link to="/entrar" className={link}>
          Entrar de novo
        </Link>
      )}
      <div className="flex flex-wrap gap-2">
        {state.step === 'needsCode' && <Button onClick={() => setState({ step: 'stepUp' })}>Digitar o código</Button>}
        {(state.step === 'unknown' || state.step === 'needsCode') && (
          <Button variant="secondary" onClick={() => void check()}>
            Verificar
          </Button>
        )}
        {(state.step === 'unknown' || state.step === 'notFound' || state.step === 'notSaved') && (
          <Button onClick={() => void submit()}>Enviar de novo</Button>
        )}
        {state.step === 'notFound' && (
          <Button
            variant="secondary"
            onClick={() => {
              removePending(userId, pending.key)
              onClose()
            }}
          >
            Desistir
          </Button>
        )}
        {(state.step === 'done' || state.step === 'failed') && (
          <Button variant="secondary" onClick={onClose}>
            {closeLabel}
          </Button>
        )}
      </div>
      <StepUpDialog
        open={state.step === 'stepUp'}
        onSubmit={(code) => api.POST('/sessions/current/step-up', { body: { code } })}
        onSuccess={() => void submit()}
        onCancel={() => setState({ step: 'needsCode' })}
        onUnauthenticated={() => setState({ step: 'unauthenticated' })}
      />
    </div>
  )
}

function Refusal({ problem }: { problem: ApiProblem }) {
  // Só interessa para second_factor_too_new: diz quando o teto acaba.
  const { data: me } = useQuery(meQuery)
  return (
    <>
      <ProblemAlert problem={problem} />
      {problem.code === 'second_factor_too_new' && me?.second_factor_trusted_at && (
        <p>O teto acaba em {formatDateTime(me.second_factor_trusted_at)}.</p>
      )}
      {problem.code === 'second_factor_required' && (
        <Link to="/seguranca/segundo-fator" className={link}>
          Ligar o segundo fator
        </Link>
      )}
      {problem.transactionId && (
        <Link to={`/transacoes/${problem.transactionId}`} className={link}>
          Ver transação
        </Link>
      )}
    </>
  )
}

function Receipt({ kind, result }: { kind: ReturnType<typeof kindOf>; result: Result }) {
  if (kind === 'reversal') return null
  if (kind === 'deposit') {
    const deposit = result as components['schemas']['Deposit']
    return (
      <>
        <p>{formatCents(deposit.amount_cents)}</p>
        <Link to={`/depositos/${deposit.id}`} className={link}>
          Acompanhar o depósito
        </Link>
      </>
    )
  }
  const transaction = result as components['schemas']['Transaction']
  return (
    <>
      <Card className="flex flex-col gap-1">
        <p className="text-3xl font-bold">{formatCents(transaction.amount_cents)}</p>
        <p>Para {transaction.destination.label}</p>
        <p className="text-muted">De {transaction.source.label}</p>
        {transaction.description && <p className="break-words">{transaction.description}</p>}
        <p className="text-sm text-muted">{formatDateTime(transaction.created_at)}</p>
        <p className="break-all text-sm text-muted">Comprovante {transaction.id}</p>
      </Card>
      {transaction.rejection_code && <p role="alert">{rejectionText[transaction.rejection_code]}</p>}
      <Link to={`/transacoes/${transaction.id}`} className={link}>
        Ver transação
      </Link>
    </>
  )
}
