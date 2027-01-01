import { Amount, EmptyState, fieldClass, ListRow } from '@flowbank/shared/components'
import { formatDateTime } from '@flowbank/shared/format'
import { useQuery } from '@tanstack/react-query'
import { useId } from 'react'
import { useSearchParams } from 'react-router'
import { api } from '../../api'
import { walletsQuery } from '../../queries'
import { describe, statusText, typeText } from './describe'
import { Pages } from './pages'

// Só vale uma chave da própria lista de textos: "constructor" não passa.
const known = <K extends string>(texts: Record<K, string>, value: string | null) =>
  (Object.keys(texts) as K[]).find((key) => key === value)

function Filter({
  label,
  all,
  value = '',
  options,
  onChange,
}: {
  label: string
  all: string
  value: string | undefined
  options: [string, string][]
  onChange: (value: string) => void
}) {
  const id = useId()
  return (
    <div className="flex min-w-0 flex-col gap-1">
      <label htmlFor={id} className="font-medium">
        {label}
      </label>
      <select id={id} value={value} onChange={(event) => onChange(event.target.value)} className={fieldClass}>
        <option value="">{all}</option>
        {options.map(([option, text]) => (
          <option key={option} value={option}>
            {text}
          </option>
        ))}
      </select>
    </div>
  )
}

export function TransactionsScreen() {
  // O endereço é a única fonte dos filtros.
  const [params, setParams] = useSearchParams()
  const carteira = params.get('carteira') || undefined
  const tipo = known(typeText, params.get('tipo'))
  const situacao = known(statusText, params.get('situacao'))
  const wallets = useQuery(walletsQuery).data ?? []
  const walletOptions = wallets.map((wallet): [string, string] => [wallet.id, wallet.name])
  // Sem a opção, a lista mostraria "Todas" e não daria para sair de uma carteira que não está nela.
  if (carteira && !wallets.some((wallet) => wallet.id === carteira)) walletOptions.push([carteira, 'Carteira escolhida'])

  function choose(name: string, value: string) {
    const next = new URLSearchParams(params)
    if (value) next.set(name, value)
    else next.delete(name)
    setParams(next, { replace: true })
  }

  return (
    <>
      <title>Histórico · FlowBank</title>
      <h1 className="mb-4 text-2xl font-bold">Histórico</h1>
      <div className="mb-4 grid gap-3 sm:grid-cols-3">
        <Filter label="Carteira" all="Todas" value={carteira} options={walletOptions} onChange={(v) => choose('carteira', v)} />
        <Filter label="Tipo" all="Todos" value={tipo} options={Object.entries(typeText)} onChange={(v) => choose('tipo', v)} />
        <Filter
          label="Situação"
          all="Todas"
          value={situacao}
          options={Object.entries(statusText)}
          onChange={(v) => choose('situacao', v)}
        />
      </div>
      <Pages
        queryKey={['transactions', 'list', carteira ?? '', tipo ?? '', situacao ?? '']}
        page={async (cursor, signal) =>
          (
            await api.GET('/transactions', {
              params: { query: { cursor, wallet_id: carteira, type: tipo, status: situacao } },
              signal,
            })
          ).data!
        }
        empty={
          <EmptyState
            title={carteira || tipo || situacao ? 'Nenhuma movimentação com estes filtros' : 'Nenhuma movimentação ainda'}
          />
        }
        row={(transaction) => {
          const { title, direction } = describe(transaction)
          return (
            <ListRow
              key={transaction.id}
              to={`/transacoes/${transaction.id}`}
              title={title}
              detail={[
                typeText[transaction.type],
                formatDateTime(transaction.created_at),
                transaction.status === 'rejected' && statusText.rejected,
              ]
                .filter(Boolean)
                .join(' · ')}
              end={<Amount cents={transaction.amount_cents} direction={direction} />}
            />
          )
        }}
      />
    </>
  )
}
