import { EmptyState, ListRow, ProblemAlert, Question, Skeleton, TextField } from '@flowbank/shared/components'
import { fieldsOf } from '@flowbank/shared/problem'
import { useAttempt } from '@flowbank/shared/useAttempt'
import { useState } from 'react'
import { api } from '../../api'
import { signedIn } from '../auth/session'

export function CustomersScreen() {
  const [q, setQ] = useState('')
  // Sem useQuery: cada consulta é auditada e só sai pelo envio; o resultado vive enquanto a tela está aberta.
  const search = useAttempt({ send: async () => (await api.GET('/customers', { params: { query: { q } } })).data!.items })
  const fieldError = fieldsOf(search.error).q
  return (
    <div className="mx-auto flex max-w-md flex-col gap-6">
      <title>Clientes · Administração FlowBank</title>
      <Question title="Clientes" submitLabel="Buscar" busy={search.isPending} onSubmit={search.mutate}>
        <ProblemAlert problem={fieldError ? null : search.error} />
        <TextField
          label="E-mail, id da pessoa ou id da carteira"
          // O navegador guardaria os e-mails digitados no preenchimento automático.
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          value={q}
          error={fieldError}
          onChange={(event) => setQ(event.target.value)}
        />
      </Question>
      <div aria-live="polite">
        {search.isPending && <Skeleton />}
        {search.data?.length === 0 && (
          <EmptyState title="Nenhum cliente com esse e-mail ou id.">A busca só encontra o texto exato.</EmptyState>
        )}
        {!!search.data?.length && (
          <ul className="divide-y divide-brand-soft">
            {search.data.map((customer) => (
              <ListRow
                key={customer.id}
                to={`/clientes/${customer.id}`}
                state={{ by: signedIn.id }}
                title={customer.display_name}
                detail={customer.email}
              />
            ))}
          </ul>
        )}
      </div>
    </div>
  )
}
