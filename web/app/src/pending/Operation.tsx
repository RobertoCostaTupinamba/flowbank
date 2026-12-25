// Uma operação com chave, do envio (ou da consulta) até o resultado. Usada pelos formulários e pelo aviso.
import { Button, Card, focusRing, ProblemAlert, StepUpDialog } from '@flowbank/shared/components'
import { formatDateTime } from '@flowbank/shared/format'
import { formatCents } from '@flowbank/shared/money'
import { ApiProblem } from '@flowbank/shared/problem'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useCallback, useEffect, useId, useRef, useState, useSyncExternalStore } from 'react'
import { Link } from 'react-router'
import { api } from '../api'
import { codeOf } from '../features/auth/problems'
import { TodayLimit } from '../features/limits/TodayLimit'
import { meQuery, walletsQuery } from '../queries'
import type { components } from '../schema'
import { rejectionText } from './labels'
import { isFinal, isSending, lookup, NotSaved, send, type Result } from './send'
import { confirmOwner, openSession, sessionEnded } from './session'
import { claim, findPending, lastSendSeenAt, refusalOf, removePending, sameRequest, StoredChanged, subscribe, type Pending } from './store'

// Lista vazia só é conclusiva em consulta iniciada 15 s depois do último envio.
const SETTLE_MS = 15_000

type State =
  | { step: 'sending' | 'checking' | 'stepUp' | 'needsCode' | 'notSaved' | 'unauthenticated' }
  // A conclusão guarda quando a consulta começou e a sessão dela: um envio mais novo a invalida.
  | { step: 'notFound'; started: number; alive: () => boolean }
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
  // Cada envio, consulta ou saída da tela começa outra vez: resposta de uma vez anterior é ignorada.
  const turn = useRef(0)
  const timer = useRef<number>(undefined)
  const codeSession = useRef<() => boolean>(undefined)
  const heading = useRef<HTMLHeadingElement>(null)
  const details = useId()
  const { key } = pending
  const lastSend = useSyncExternalStore(subscribe, () => lastSendSeenAt(userId, key))
  const refusal = useSyncExternalStore(subscribe, () => refusalOf(userId, key))

  const begin = useCallback(() => {
    window.clearTimeout(timer.current)
    const mine = ++turn.current
    return () => mine === turn.current
  }, [])
  const finish = useCallback(
    (next: State) => {
      setState(next)
      // Saldo, extrato, histórico, início e limite do dia mudaram.
      void client.invalidateQueries()
    },
    [client],
  )
  const fail = useCallback((error: unknown) => {
    const problem = error instanceof ApiProblem ? error : undefined
    setState(problem?.code === 'unauthenticated' ? { step: 'unauthenticated' } : { step: 'unknown', problem })
  }, [])

  const check = useCallback(
    async function check() {
      const current = begin()
      setState({ step: 'checking' })
      const started = performance.now()
      const settled = () => started >= lastSendSeenAt(userId, key) + SETTLE_MS
      const again = () => {
        const left = lastSendSeenAt(userId, key) + SETTLE_MS - performance.now()
        timer.current = window.setTimeout(() => void check(), Math.max(0, Math.ceil(left)))
      }
      const alive = openSession(userId)
      const ask = async () => {
        try {
          return await lookup(pending)
        } catch (error) {
          if (codeOf(error) !== 'unauthenticated' || !current() || !alive()) throw error
        }
        // Este 401 pode ser do token que um código acabou de trocar: com a sessão confirmada, pergunta só mais uma vez.
        await confirmOwner(userId, alive)
        return lookup(pending).catch((error: unknown) => {
          // A sessão vale: o resultado fica em aberto, com "Verificar".
          throw codeOf(error) === 'unauthenticated' ? new Error('consulta recusada com a sessão valendo') : error
        })
      }
      try {
        if (!alive()) throw sessionEnded()
        const result = await ask()
        if (!current()) return
        if (!alive()) throw sessionEnded()
        if (result) {
          removePending(userId, key)
          return finish({ step: 'done', result })
        }
        if (!settled()) return again()
        await confirmOwner(userId, alive)
        if (!current()) return
        if (!settled()) return again()
        setState({ step: 'notFound', started, alive })
      } catch (error) {
        if (current()) fail(error)
      }
    },
    [begin, fail, finish, key, pending, userId],
  )

  const submit = useCallback(async () => {
    const current = begin()
    setState({ step: 'sending' })
    try {
      const result = await send(userId, pending)
      if (current()) finish({ step: 'done', result })
    } catch (error) {
      if (!current()) return
      if (error instanceof StoredChanged) return check()
      if (error instanceof NotSaved) return setState({ step: 'notSaved' })
      if (error instanceof ApiProblem && error.code === 'step_up_required') return setState({ step: 'stepUp' })
      if (error instanceof ApiProblem && isFinal(error)) return finish({ step: 'failed', problem: error })
      fail(error)
    }
  }, [begin, check, fail, finish, pending, userId])

  useEffect(() => {
    // Um envio desta chave ainda corre: acompanha em vez de consultar.
    void (start === 'send' || isSending(userId, pending) ? submit() : check())
    return () => void begin()
    // eslint-disable-next-line react-hooks/exhaustive-deps -- só na montagem: a chave não muda
  }, [])
  // Outro envio da mesma chave, em outra aba: o "não foi registrada" de antes já não vale.
  const outdated = state.step === 'notFound' && state.started < lastSend + SETTLE_MS
  useEffect(() => {
    if (outdated) void check()
  }, [check, outdated])
  useEffect(() => (own ? claim(pending.key) : undefined), [own, pending.key])

  // O resultado encontrado vale mais que a recusa, e ela mais que uma consulta que não encontra nada.
  // Enquanto a nova consulta não começa, a conclusão vencida já não aparece.
  const shown: State =
    refusal && state.step !== 'done' ? { step: 'failed', problem: refusal } : outdated ? { step: 'checking' } : state
  const { step } = shown
  // Outra aba encerrou a operação, ou o guardado mudou: nada é enviado por cima.
  const intact = sameRequest(findPending(userId, key), pending)
  function giveUp({ started, alive }: Extract<State, { step: 'notFound' }>) {
    if (!alive()) return setState({ step: 'unauthenticated' })
    // Confere de novo no toque: o aviso de outra aba pode ainda não ter chegado.
    // shortcut: ler e apagar não é uma operação só; se outra aba enviar entre as duas, trocar por navigator.locks.
    if (started < lastSendSeenAt(userId, key) + SETTLE_MS) return void check()
    removePending(userId, key)
    onClose()
  }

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
  }[step]
  const rejected = shown.step === 'done' && 'status' in shown.result && shown.result.status === 'rejected'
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
      {step !== 'done' && <Details id={details} userId={userId} pending={pending} />}
      <div role="status">
        {step === 'sending' && 'Enviando o pedido…'}
        {step === 'checking' && 'Verificando se a operação foi concluída…'}
        {step === 'notFound' &&
          (intact
            ? 'Ela não foi registrada. Enviar de novo não cria uma segunda cobrança.'
            : 'Ela não foi registrada, e o pedido foi encerrado ou alterado fora desta tela.')}
        {step === 'unauthenticated' && 'Entre de novo para conferir o que aconteceu.'}
      </div>
      {shown.step === 'notSaved' && (
        <p role="alert" className="text-red-700">
          Não foi possível guardar o pedido neste navegador.
        </p>
      )}
      {shown.step === 'unknown' && shown.problem?.status === 429 && <ProblemAlert problem={shown.problem} />}
      {shown.step === 'failed' && <Refusal problem={shown.problem} />}
      {shown.step === 'done' && <Receipt kind={kindOf(pending)} result={shown.result} />}
      {shown.step === 'unauthenticated' && (
        <Link to="/entrar" className={link}>
          Entrar de novo
        </Link>
      )}
      <div className="flex flex-wrap gap-2">
        {shown.step === 'needsCode' && <Button onClick={() => setState({ step: 'stepUp' })}>Digitar o código</Button>}
        {['unknown', 'needsCode', 'notSaved', 'unauthenticated'].includes(step) && (
          <Button variant="secondary" aria-describedby={details} onClick={() => void check()}>
            Verificar
          </Button>
        )}
        {(step === 'unknown' || step === 'notSaved' || (step === 'notFound' && intact)) && (
          <Button aria-describedby={details} onClick={() => void submit()}>
            Enviar de novo
          </Button>
        )}
        {shown.step === 'notFound' && (
          <Button variant="secondary" aria-describedby={details} onClick={() => giveUp(shown)}>
            {intact ? 'Desistir' : closeLabel}
          </Button>
        )}
        {(shown.step === 'done' || shown.step === 'failed') && (
          <Button variant="secondary" onClick={onClose}>
            {closeLabel}
          </Button>
        )}
      </div>
      <StepUpDialog
        open={shown.step === 'stepUp'}
        onSubmit={async (code) => {
          codeSession.current = openSession(userId)
          if (!codeSession.current()) throw sessionEnded()
          await api.POST('/sessions/current/step-up', { body: { code } })
        }}
        // A resposta pode chegar depois de sair e entrar de novo: o envio era da sessão em que o código foi digitado.
        onSuccess={() => (codeSession.current?.() ? void submit() : setState({ step: 'unauthenticated' }))}
        onCancel={() => setState({ step: 'needsCode' })}
        onUnauthenticated={() => setState({ step: 'unauthenticated' })}
      />
    </div>
  )
}

// O bastante para distinguir dois pedidos de mesmo valor.
function Details({ id, userId, pending }: { id: string; userId: string; pending: Pending }) {
  const { data: wallets } = useQuery(walletsQuery)
  const walletName = (walletId: string) => wallets?.find((w) => w.id === walletId)?.name ?? `carteira ${walletId}`
  const { route, body } = pending
  return (
    <div id={id} className="flex flex-col gap-1 text-muted">
      <p>
        {nouns[kindOf(pending)].of}
        {'amount_cents' in body && ` de ${formatCents(body.amount_cents)}`}
      </p>
      {route === '/transfers' && (
        <>
          <p className="break-words">De {walletName(body.source_wallet_id)}</p>
          <p className="break-words">
            Para a carteira <span className="break-all">{body.destination_wallet_id}</span>
          </p>
          {body.description && <p className="break-words">{body.description}</p>}
        </>
      )}
      {route === '/deposits' && <p className="break-words">Em {walletName(body.wallet_id)}</p>}
      {'reason' in body && <p className="break-words">{body.reason}</p>}
      <p className="text-sm">
        Último envio em {formatDateTime(new Date(findPending(userId, pending.key)?.sentAt ?? pending.sentAt).toISOString())}
      </p>
    </div>
  )
}

function Refusal({ problem }: { problem: ApiProblem }) {
  // Só interessa para second_factor_too_new: qual é o teto e quando ele acaba.
  const { data: me } = useQuery(meQuery)
  return (
    <>
      <ProblemAlert problem={me && problem.code === 'second_factor_too_new' ? tooNew(problem, me.step_up_above_cents) : problem} />
      {problem.code === 'daily_limit_exceeded' && <LimitInfo />}
      {problem.code === 'daily_deposit_limit_exceeded' && renewal}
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

// A mensagem do servidor só fala em ligar, e a espera vale também para quem trocou de aparelho.
const tooNew = ({ code, status }: ApiProblem, ceiling: number) =>
  new ApiProblem({
    code,
    status,
    title: `Seu segundo fator foi ligado ou trocado há menos de 24 horas. Até completar esse prazo, você pode enviar até ${formatCents(ceiling)} por dia.`,
  })

const renewal = <p>O limite se renova à meia-noite, no horário de Brasília.</p>

function LimitInfo() {
  const { data: me, dataUpdatedAt } = useQuery(meQuery)
  return (
    <>
      {me && <TodayLimit me={me} now={dataUpdatedAt} />}
      {renewal}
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
      {transaction.rejection_code === 'daily_limit_exceeded' && <LimitInfo />}
      <Link to={`/transacoes/${transaction.id}`} className={link}>
        Ver transação
      </Link>
    </>
  )
}
