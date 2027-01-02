import { Amount, Button, EmptyState, ListRow, TextField } from '@flowbank/shared/components'
import { formatDateTime } from '@flowbank/shared/format'
import { formatCents } from '@flowbank/shared/money'
import { useQuery } from '@tanstack/react-query'
import { useEffect, useRef } from 'react'
import { useParams, useSearchParams } from 'react-router'
import { api } from '../../api'
import { walletsQuery } from '../../queries'
import { typeText } from '../transactions/describe'
import { Pages } from '../transactions/pages'

// O JavaScript aceita 31 de fevereiro e vira o dia para março: só vale o dia que volta igual.
function validDay(value: string | null) {
  if (value?.length !== 10 || value < '2000-01-01') return undefined
  const date = new Date(value)
  return !Number.isNaN(date.getTime()) && date.toISOString().startsWith(value) ? value : undefined
}

export function StatementScreen() {
  const { walletId = '' } = useParams()
  const wallet = useQuery(walletsQuery).data?.find((w) => w.id === walletId)
  // O endereço é a única fonte do período.
  const [params, setParams] = useSearchParams()
  const de = validDay(params.get('de'))
  const ate = validDay(params.get('ate'))
  const inverted = de !== undefined && ate !== undefined && de > ate
  // Campo em que já se digitou ignora o novo defaultValue: reset() o traz de volta ao endereço sem perder o foco.
  const form = useRef<HTMLFormElement>(null)
  useEffect(() => form.current?.reset(), [walletId, de, ate])
  return (
    <>
      <title>Extrato · FlowBank</title>
      <h1 className="text-2xl font-bold">Extrato</h1>
      <p className="mb-4 text-muted">{wallet?.name}</p>
      {/* Os campos não são controlados para não atrapalhar quem digita a data; o navegador barra a incompleta. */}
      <form
        ref={form}
        className="mb-4 grid grid-cols-1 gap-3 sm:grid-cols-2"
        onSubmit={(event) => {
          event.preventDefault()
          const fields = new FormData(event.currentTarget)
          const next = new URLSearchParams(params)
          for (const name of ['de', 'ate']) {
            const value = fields.get(name) as string
            if (value) next.set(name, value)
            else next.delete(name)
          }
          setParams(next, { replace: true })
        }}
      >
        <TextField
          label="Data inicial"
          type="date"
          name="de"
          min="2000-01-01"
          max="9999-12-31"
          defaultValue={de}
          error={inverted ? 'Escolha uma data inicial que não seja depois da final.' : undefined}
        />
        <TextField label="Data final" type="date" name="ate" min="2000-01-01" max="9999-12-31" defaultValue={ate} />
        <Button type="submit" className="sm:col-span-2">
          Filtrar
        </Button>
      </form>
      {!inverted && (
        <Pages
          queryKey={['statement', walletId, de ?? '', ate ?? '']}
          page={async (cursor, signal) =>
            (
              await api.GET('/wallets/{wallet_id}/statement', {
                params: { path: { wallet_id: walletId }, query: { cursor, from: de, to: ate } },
                signal,
              })
            ).data!
          }
          empty={<EmptyState title={de || ate ? 'Nenhum lançamento neste período' : 'Nenhum lançamento nesta carteira'} />}
          row={(entry) => (
            <ListRow
              key={entry.transaction_id}
              to={`/transacoes/${entry.transaction_id}`}
              title={entry.counterparty_label}
              detail={`${typeText[entry.type]} · ${formatDateTime(entry.created_at)}`}
              end={
                <>
                  <Amount cents={entry.amount_cents} direction={entry.amount_cents < 0 ? 'out' : 'in'} />
                  <span className="block text-sm text-muted">Saldo {formatCents(entry.balance_after_cents)}</span>
                </>
              }
            />
          )}
        />
      )}
    </>
  )
}
