import { Card, EmptyState, MoneyField, ProblemAlert, Question, Skeleton, TextField, focusRing } from '@flowbank/shared/components'
import { formatCents, parseCents } from '@flowbank/shared/money'
import { ApiProblem } from '@flowbank/shared/problem'
import { useMutation, useQuery } from '@tanstack/react-query'
import { useId, useState } from 'react'
import { api } from '../../api'
import { Operation } from '../../pending/Operation'
import { claim, listPending, savePending, type Pending } from '../../pending/store'
import { meQuery, walletsQuery } from '../../queries'
import type { components } from '../../schema'

type Wallet = components['schemas']['Wallet']
type Option = { id: string; label: string; detail?: string; disabled?: boolean }
type Destination = { id: string; name: string }
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/

export function TransferScreen() {
  const me = useQuery(meQuery)
  const wallets = useQuery(walletsQuery)
  // Trocar a chave recomeça o formulário do zero.
  const [run, setRun] = useState(0)
  return (
    <>
      <title>Transferir · FlowBank</title>
      {me.data && wallets.data ? (
        <TransferForm key={run} userId={me.data.id} wallets={wallets.data} restart={() => setRun(run + 1)} />
      ) : (
        <>
          <h1 className="mb-4 text-2xl font-bold">Transferir</h1>
          {(me.error ?? wallets.error) ? <ProblemAlert problem={me.error ?? wallets.error} /> : <Skeleton />}
        </>
      )}
    </>
  )
}

function TransferForm({ userId, wallets, restart }: { userId: string; wallets: Wallet[]; restart: () => void }) {
  const active = wallets.filter((w) => !w.frozen)
  const askSource = wallets.length > 1
  const [step, setStep] = useState<'source' | 'destination' | 'amount' | 'description' | 'review'>(
    askSource ? 'source' : 'destination',
  )
  const [sourceId, setSourceId] = useState(active.length === 1 ? active[0]!.id : '')
  const [ownId, setOwnId] = useState('')
  const [code, setCode] = useState('')
  const [destination, setDestination] = useState<Destination>()
  const [amount, setAmount] = useState('')
  const [description, setDescription] = useState('')
  const [error, setError] = useState<string>()
  const [operation, setOperation] = useState<Pending>()
  // Só por envio do formulário: cada consulta gasta uma tentativa da pessoa no servidor.
  const lookup = useMutation({
    mutationFn: async (wallet_id: string) =>
      (await api.GET('/recipients/{wallet_id}', { params: { path: { wallet_id } } })).data!,
  })

  if (operation)
    return <Operation own userId={userId} pending={operation} start="send" closeLabel="Nova transferência" onClose={restart} />
  if (wallets.length === 0)
    return (
      <>
        <h1 className="mb-4 text-2xl font-bold">Transferir</h1>
        <EmptyState title="Você ainda não tem carteira" action={{ to: '/carteiras', label: 'Criar carteira' }}>
          Crie uma carteira para transferir.
        </EmptyState>
      </>
    )

  const source = wallets.find((w) => w.id === sourceId)
  if (active.length === 0)
    return (
      <>
        <h1 className="mb-4 text-2xl font-bold">Transferir</h1>
        <EmptyState title="Carteira bloqueada" action={{ to: '/carteiras', label: 'Ver carteiras' }}>
          Uma carteira bloqueada recebe, mas não envia.
        </EmptyState>
      </>
    )
  const others = wallets.filter((w) => w.id !== sourceId)
  const cents = parseCents(amount)

  const go = (next: typeof step) => {
    setError(undefined)
    setStep(next)
  }

  async function chooseDestination() {
    setError(undefined)
    const own = others.find((w) => w.id === ownId)
    if (own) {
      setDestination({ id: own.id, name: own.name })
      return go('amount')
    }
    const id = code.trim().toLowerCase()
    if (!UUID.test(id)) return setError('Confira o código: ele tem 36 caracteres, como na tela da carteira.')
    if (id === sourceId) return setError('O destino precisa ser diferente da origem.')
    try {
      const found = await lookup.mutateAsync(id)
      setDestination({ id, name: found.display_name })
      go('amount')
    } catch (failure) {
      const problem = failure instanceof ApiProblem ? failure : undefined
      if (problem?.code === 'not_found') setError('Não encontramos carteira com esse código.')
      else if (problem?.retryAfter) setError(`${problem.message} Espere ${problem.retryAfter} s para tentar de novo.`)
      else setError(problem?.message ?? 'Algo deu errado. Tente de novo.')
    }
  }

  const body = {
    source_wallet_id: sourceId,
    destination_wallet_id: destination?.id ?? '',
    amount_cents: cents ?? 0,
    ...(description.trim() && { description: description.trim() }),
  }
  const duplicated = listPending(userId).some(
    (p) =>
      p.route === '/transfers' &&
      p.body.source_wallet_id === body.source_wallet_id &&
      p.body.destination_wallet_id === body.destination_wallet_id &&
      p.body.amount_cents === body.amount_cents,
  )

  // A chave nasce aqui, uma vez, e é guardada antes de qualquer envio.
  function confirm() {
    const pending: Pending = { key: crypto.randomUUID(), route: '/transfers', body, sentAt: 0 }
    const release = claim(pending.key)
    try {
      savePending(userId, pending)
    } catch {
      release()
      return setError('Não foi possível guardar o pedido neste navegador. Nada foi enviado.')
    }
    setOperation(pending)
  }

  if (step === 'source')
    return (
      <Question
        title="De qual carteira?"
        onSubmit={() => (sourceId ? go('destination') : setError('Escolha a carteira.'))}
      >
        <Choices
          key="source"
          legend="Carteira de origem"
          value={sourceId}
          onChange={(id) => {
            setSourceId(id)
            setOwnId('')
          }}
          error={error}
          options={wallets.map((w) => ({
            id: w.id,
            label: w.name,
            detail: w.frozen ? 'Bloqueada: recebe, mas não envia' : formatCents(w.balance_cents),
            disabled: w.frozen,
          }))}
        />
      </Question>
    )
  if (step === 'destination')
    return (
      <Question
        title="Para quem você quer transferir?"
        busy={lookup.isPending}
        onBack={askSource ? () => go('source') : undefined}
        onSubmit={() => void chooseDestination()}
      >
        {others.length > 0 && (
          <Choices
            key="own"
            legend="Destino"
            value={ownId}
            onChange={setOwnId}
            options={[
              { id: '', label: 'Outra pessoa, pelo código' },
              ...others.map((w) => ({ id: w.id, label: w.name, detail: 'Sua carteira' })),
            ]}
          />
        )}
        {ownId === '' && (
          <TextField
            key="code"
            label="Código da carteira de destino"
            value={code}
            onChange={(event) => setCode(event.target.value)}
            error={error}
            autoComplete="off"
            spellCheck={false}
          />
        )}
      </Question>
    )
  if (step === 'amount')
    return (
      <Question
        title="Qual o valor?"
        onBack={() => go('destination')}
        onSubmit={() => (cents ? go('description') : setError('Digite um valor como 1.234,56, até 1.000.000,00.'))}
      >
        <p className="text-muted">Para {destination!.name}</p>
        <MoneyField
          key="amount"
          label="Valor"
          value={amount}
          onChange={(text) => {
            setAmount(text)
            setError(undefined)
          }}
          error={error}
        />
        {source && <p className="text-sm text-muted">Saldo: {formatCents(source.balance_cents)}</p>}
      </Question>
    )
  if (step === 'description')
    return (
      <Question title="Quer escrever uma descrição?" onBack={() => go('amount')} onSubmit={() => go('review')}>
        <TextField
          key="description"
          label="Descrição (opcional)"
          value={description}
          maxLength={140}
          onChange={(event) => setDescription(event.target.value)}
        />
      </Question>
    )
  return (
    <Question
      title="Confirme a transferência"
      submitLabel={duplicated ? 'Transferir outra vez' : 'Transferir'}
      onBack={() => go('description')}
      onSubmit={confirm}
    >
      <Card key="review" className="flex flex-col gap-1">
        <p className="text-3xl font-bold">{formatCents(body.amount_cents)}</p>
        <p className="break-words">Para {destination!.name}</p>
        <p className="text-muted">De {source!.name}</p>
        {body.description && <p className="break-words">{body.description}</p>}
      </Card>
      {duplicated && (
        <p className="font-medium">Já há um envio igual sem resposta. Confirmar cria outra transferência.</p>
      )}
      {error && (
        <p role="alert" className="text-red-700">
          {error}
        </p>
      )}
    </Question>
  )
}

function Choices({
  legend,
  options,
  value,
  onChange,
  error,
}: {
  legend: string
  options: Option[]
  value: string
  onChange: (id: string) => void
  error?: string
}) {
  const name = useId()
  return (
    <fieldset className="flex flex-col gap-2" aria-describedby={error ? `${name}-error` : undefined}>
      <legend className="sr-only">{legend}</legend>
      {options.map((option) => (
        <label
          key={option.id}
          className="flex min-h-14 cursor-pointer items-center gap-3 rounded-2xl border border-muted px-4 py-2 has-checked:border-brand has-checked:bg-brand-soft has-disabled:cursor-not-allowed has-disabled:text-muted"
        >
          <input
            type="radio"
            name={name}
            checked={value === option.id}
            disabled={option.disabled}
            onChange={() => onChange(option.id)}
            className={`size-5 accent-brand ${focusRing}`}
          />
          <span className="min-w-0 break-words">
            <span className="block font-medium">{option.label}</span>
            {option.detail && <span className="block text-sm text-muted">{option.detail}</span>}
          </span>
        </label>
      ))}
      {error && (
        <p id={`${name}-error`} role="alert" className="text-sm text-red-700">
          {error}
        </p>
      )}
    </fieldset>
  )
}
