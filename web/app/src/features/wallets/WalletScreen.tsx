import { Amount, Button, Card, focusRing, ProblemAlert, QuickAction, Skeleton, TextField } from '@flowbank/shared/components'
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useParams } from 'react-router'
import { api } from '../../api'
import { live } from '../../queries'

export function WalletScreen() {
  const id = useParams().walletId!
  // A cópia vale para a carteira em que foi feita.
  const [copied, setCopied] = useState<{ id: string; ok: boolean }>()
  const wallet = useQuery({
    ...live,
    queryKey: ['wallets', id],
    queryFn: async ({ signal }) => (await api.GET('/wallets/{wallet_id}', { params: { path: { wallet_id: id } }, signal })).data!,
  })

  async function copy() {
    try {
      await navigator.clipboard.writeText(id)
      setCopied({ id, ok: true })
    } catch {
      setCopied({ id, ok: false })
    }
  }

  return (
    <div className="mx-auto flex max-w-md flex-col gap-6">
      <title>Carteira · FlowBank</title>
      <h1 className="text-2xl font-bold">Carteira</h1>
      <ProblemAlert problem={wallet.error} />
      {wallet.data ? (
        <>
          <section>
            <h2 className="break-words font-bold">{wallet.data.name}</h2>
            <p>
              <Amount cents={wallet.data.balance_cents} className="text-4xl" />
            </p>
          </section>
          {wallet.data.frozen && <Card className="font-medium">Carteira bloqueada: recebe, mas não envia.</Card>}
          <div className="grid grid-cols-3 gap-2">
            <QuickAction to="/transferir" icon="transfer" label="Transferir" />
            <QuickAction to="/depositos/novo" icon="deposit" label="Depositar" />
            <QuickAction to={`/carteiras/${id}/extrato`} icon="statement" label="Extrato" />
          </div>
          <Card className="flex flex-col items-start gap-2">
            <h2 className="font-bold">Código para receber</h2>
            <p className="text-sm text-muted">Passe este código para quem vai transferir para você.</p>
            {copied?.id === id && !copied.ok ? (
              <div className="w-full">
                <TextField label="Código da carteira" readOnly value={id} onFocus={(event) => event.target.select()} />
              </div>
            ) : (
              <p className="break-all font-mono">{id}</p>
            )}
            <Button variant="secondary" onClick={() => void copy()}>
              Copiar código
            </Button>
            {copied?.id === id && (
              <p role="status">
                {copied.ok ? 'Código copiado.' : 'Não foi possível copiar: selecione o código acima e copie pelo teclado.'}
              </p>
            )}
          </Card>
        </>
      ) : (
        !wallet.error && <Skeleton />
      )}
      <Link
        to="/carteiras"
        className={`inline-flex min-h-11 items-center self-start rounded-sm font-semibold text-brand underline ${focusRing}`}
      >
        Ver minhas carteiras
      </Link>
    </div>
  )
}
