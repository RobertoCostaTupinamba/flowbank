import { ApiProblem } from '../problem'

// Aceita o `error` do TanStack Query direto. Mensagem de erro que não veio da API não vai para a tela.
export function ProblemAlert({ problem }: { problem: unknown }) {
  if (!problem) return null
  const api = problem instanceof ApiProblem ? problem : null
  return (
    <div role="alert" className="rounded-2xl border border-red-700 bg-red-50 p-4 text-red-900">
      <p className="font-medium">{api ? api.message : 'Algo deu errado. Tente de novo.'}</p>
      {api && Object.keys(api.fields).length > 0 && (
        <ul className="mt-2 list-disc pl-5">
          {Object.entries(api.fields).map(([field, message]) => (
            <li key={field}>{message}</li>
          ))}
        </ul>
      )}
      {api?.retryAfter !== undefined && <p className="mt-2">Espere {api.retryAfter} s para tentar de novo.</p>}
    </div>
  )
}
