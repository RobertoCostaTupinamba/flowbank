import { Amount, Button, ListRow, ProblemAlert, Skeleton, TextField } from '@flowbank/shared/components'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { api } from '../../api'
import { walletsQuery } from '../../queries'
import { fieldsOf } from '../auth/problems'

export function WalletsScreen() {
  const queryClient = useQueryClient()
  const wallets = useQuery(walletsQuery)
  const [name, setName] = useState('')
  const create = useMutation({
    mutationFn: () => api.POST('/wallets', { body: { name } }),
    onSuccess: () => setName(''),
    // Também na falha: sem resposta, a carteira pode ter sido criada, e a lista diz a verdade.
    onSettled: () => queryClient.invalidateQueries({ queryKey: ['wallets'] }),
  })
  return (
    <div className="mx-auto flex max-w-md flex-col gap-8">
      <title>Carteiras · FlowBank</title>
      <h1 className="text-2xl font-bold">Carteiras</h1>
      <ProblemAlert problem={wallets.error} />
      {wallets.data === undefined ? (
        !wallets.error && <Skeleton />
      ) : wallets.data.length === 0 ? (
        <p className="text-muted">Você ainda não tem carteira.</p>
      ) : (
        <ul className="divide-y divide-brand-soft">
          {wallets.data.map((wallet) => (
            <ListRow
              key={wallet.id}
              to={`/carteiras/${wallet.id}`}
              title={wallet.name}
              detail={wallet.frozen ? 'Bloqueada para envio' : undefined}
              end={<Amount cents={wallet.balance_cents} />}
            />
          ))}
        </ul>
      )}
      <form
        noValidate
        className="flex flex-col gap-3"
        onSubmit={(event) => {
          event.preventDefault()
          if (!create.isPending) create.mutate()
        }}
      >
        <ProblemAlert problem={create.error} />
        <TextField
          label="Nome da nova carteira"
          autoComplete="off"
          value={name}
          error={fieldsOf(create.error).name}
          onChange={(event) => setName(event.target.value)}
        />
        <Button type="submit" disabled={create.isPending}>
          Criar carteira
        </Button>
      </form>
    </div>
  )
}
