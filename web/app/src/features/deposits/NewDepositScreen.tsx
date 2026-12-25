import { Card, EmptyState, MoneyField, ProblemAlert, Question, Skeleton } from '@flowbank/shared/components'
import { formatCents, parseCents } from '@flowbank/shared/money'
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Operation } from '../../pending/Operation'
import { useStart } from '../../pending/useStart'
import { meQuery, walletsQuery } from '../../queries'
import type { components } from '../../schema'
import { Choices } from '../transfers/Choices'

type Wallet = components['schemas']['Wallet']
const MAX_CENTS = 1_000_000

export function NewDepositScreen() {
  const me = useQuery(meQuery)
  const wallets = useQuery(walletsQuery)
  const [run, setRun] = useState(0)
  return (
    <>
      <title>Novo depósito · FlowBank</title>
      {me.data && wallets.data ? (
        <DepositForm key={`${me.data.id} ${run}`} userId={me.data.id} wallets={wallets.data} restart={() => setRun(run + 1)} />
      ) : (
        <>
          <h1 className="mb-4 text-2xl font-bold">Novo depósito</h1>
          {(me.error ?? wallets.error) ? <ProblemAlert problem={me.error ?? wallets.error} /> : <Skeleton />}
        </>
      )}
    </>
  )
}

function DepositForm({ userId, wallets, restart }: { userId: string; wallets: Wallet[]; restart: () => void }) {
  const active = wallets.filter((w) => !w.frozen)
  const askWallet = wallets.length > 1
  const [step, setStep] = useState<'wallet' | 'amount' | 'review'>(askWallet ? 'wallet' : 'amount')
  const [walletId, setWalletId] = useState(active.length === 1 ? active[0]!.id : '')
  const [amount, setAmount] = useState('')
  const [error, setError] = useState<string>()
  const { operation, error: notSaved, start } = useStart(userId)

  if (operation)
    return <Operation own userId={userId} pending={operation} start="send" closeLabel="Novo depósito" onClose={restart} />
  if (active.length === 0)
    return (
      <>
        <h1 className="mb-4 text-2xl font-bold">Novo depósito</h1>
        {wallets.length === 0 ? (
          <EmptyState title="Você ainda não tem carteira" action={{ to: '/carteiras', label: 'Criar carteira' }}>
            Crie uma carteira para depositar.
          </EmptyState>
        ) : (
          <EmptyState title="Carteira bloqueada" action={{ to: '/carteiras', label: 'Ver carteiras' }}>
            Uma carteira bloqueada não aceita pedido de depósito.
          </EmptyState>
        )}
      </>
    )

  const cents = parseCents(amount)
  const valid = cents !== null && cents > 0 && cents <= MAX_CENTS
  const go = (next: typeof step) => {
    setError(undefined)
    setStep(next)
  }

  if (step === 'wallet')
    return (
      <Question title="Em qual carteira?" onSubmit={() => (walletId ? go('amount') : setError('Escolha a carteira.'))}>
        <Choices
          key="wallet"
          legend="Carteira"
          value={walletId}
          onChange={setWalletId}
          error={error}
          options={wallets.map((w) => ({
            id: w.id,
            label: w.name,
            detail: w.frozen ? 'Bloqueada' : formatCents(w.balance_cents),
            disabled: w.frozen,
          }))}
        />
      </Question>
    )
  if (step === 'amount')
    return (
      <Question
        title="Quanto você quer depositar?"
        onBack={askWallet ? () => go('wallet') : undefined}
        onSubmit={() => (valid ? go('review') : setError('Digite um valor de 0,01 a 10.000,00.'))}
      >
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
      </Question>
    )
  return (
    <Question
      title="Confirme o depósito"
      submitLabel="Pedir depósito"
      onBack={() => go('amount')}
      onSubmit={() => start({ route: '/deposits', body: { wallet_id: walletId, amount_cents: cents! } })}
    >
      <Card key="review" className="flex flex-col gap-1">
        <p className="text-3xl font-bold">{formatCents(cents!)}</p>
        <p className="text-muted">Em {wallets.find((w) => w.id === walletId)!.name}</p>
      </Card>
      <p className="text-muted">O pagamento é feito depois, na página do provedor fictício.</p>
      {notSaved && (
        <p role="alert" className="text-red-700">
          {notSaved}
        </p>
      )}
    </Question>
  )
}
