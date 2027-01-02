import { Amount, Button, Card, EmptyState, focusRing, ListRow, ProblemAlert, Skeleton } from '@flowbank/shared/components'
import { formatDate, formatDateTime } from '@flowbank/shared/format'
import { codeOf } from '@flowbank/shared/problem'
import { useQuery } from '@tanstack/react-query'
import { useEffect, useState, type ReactNode } from 'react'
import { Link, Navigate, useLocation, useNavigate, useParams } from 'react-router'
import { api } from '../../api'
import { signedIn } from '../auth/session'
import { WalletActions } from './WalletActions'

export function CustomerScreen() {
  const id = useParams().userId!
  const [dialogs, setDialogs] = useState<HTMLDivElement | null>(null)
  const location = useLocation()
  const navigate = useNavigate()
  // O histórico da aba guarda o id do administrador que abriu a ficha (nada do cliente): sem isso, o Voltar de
  // quem entra depois a consultaria, e a consulta é auditada no nome dele.
  const by = (location.state as { by?: string } | null)?.by
  const foreign = !!by && by !== signedIn.id
  // Entrada sem o id (endereço digitado, a âncora "Ir para o conteúdo"): passa a ser de quem a está vendo.
  useEffect(() => {
    if (!by) void navigate(location, { replace: true, state: { by: signedIn.id } })
  }, [by, location, navigate])
  const customer = useQuery({
    enabled: !foreign,
    queryKey: ['customers', id],
    queryFn: async ({ signal }) => (await api.GET('/customers/{user_id}', { params: { path: { user_id: id } }, signal })).data!,
    gcTime: 0,
    retry: false,
    refetchInterval: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    // Sem rede o pedido falha na hora; no modo padrão ficaria parado e sairia sozinho na volta dela.
    networkMode: 'always',
  })
  // 400 é um id mal formado no endereço: para quem lê, é o mesmo que não existir.
  const missing = ['not_found', 'invalid_request'].includes(codeOf(customer.error) ?? '')
  // Um "Atualizar" que volta "não encontrado" não deixa os dados antigos ao lado da mensagem.
  const data = missing ? undefined : customer.data
  if (foreign) return <Navigate to="/clientes" replace />
  return (
    <div className="mx-auto flex max-w-md flex-col gap-6">
      <title>Cliente · Administração FlowBank</title>
      <h1 className="text-2xl font-bold">Cliente</h1>
      {!data && !customer.error && <Skeleton />}
      {data && (
        <>
          <Card className="flex flex-col gap-3">
            <h2 className="break-words text-lg font-bold">{data.customer.display_name}</h2>
            <dl className="flex flex-col gap-2">
              <Info label="E-mail">{data.customer.email}</Info>
              <Info label="Id">
                <span className="break-all font-mono">{data.customer.id}</span>
              </Info>
              <Info label="Cliente desde">{formatDate(data.customer.created_at)}</Info>
              <Info label="Segundo fator">{data.second_factor_enabled ? 'Ligado' : 'Desligado'}</Info>
              <Info label="Limite diário">
                <Amount cents={data.daily_limit_cents} />
              </Info>
              <Info label="Usado hoje">
                <Amount cents={data.daily_used_cents} />
              </Info>
            </dl>
          </Card>
          {data.wallets.length === 0 ? (
            <EmptyState title="Este cliente ainda não tem carteira." />
          ) : (
            <section>
              <h2 id="carteiras" className="text-lg font-bold">
                Carteiras
              </h2>
              <ul aria-labelledby="carteiras" className="divide-y divide-brand-soft">
                {data.wallets.map((wallet) => (
                  <ListRow
                    key={wallet.id}
                    title={wallet.name}
                    detail={
                      <>
                        <span className="block break-all font-mono">{wallet.id}</span>
                        {wallet.frozen_at && <span className="block">Bloqueada desde {formatDateTime(wallet.frozen_at)}</span>}
                        <WalletActions wallet={wallet} dialogs={dialogs} onChanged={() => void customer.refetch()} />
                      </>
                    }
                    end={<Amount cents={wallet.balance_cents} />}
                  />
                ))}
              </ul>
              <div ref={setDialogs} />
            </section>
          )}
        </>
      )}
      {/* Depois dos dados, junto do botão: a falha de um "Atualizar" aparece onde a pessoa está. */}
      <ProblemAlert problem={customer.error} />
      {missing && (
        <Link
          to="/clientes"
          className={`inline-flex min-h-11 items-center self-start rounded-sm font-semibold text-brand underline ${focusRing}`}
        >
          Voltar à busca
        </Link>
      )}
      {!missing && (
        <Button variant="secondary" className="self-start" disabled={customer.isFetching} onClick={() => void customer.refetch()}>
          Atualizar
        </Button>
      )}
    </div>
  )
}

const Info = ({ label, children }: { label: string; children: ReactNode }) => (
  <div className="break-words">
    <dt className="text-sm text-muted">{label}</dt>
    <dd>{children}</dd>
  </div>
)
