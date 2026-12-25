// Numa tela: const { data: me, error } = useQuery(meQuery)
// data fica undefined até chegar (mostre <Skeleton />); error é um ApiProblem (<ProblemAlert problem={error} />).
// Outra consulta de tela que deva se atualizar usa queryOptions({ ...live, queryKey, queryFn }).
import { focusManager, queryOptions } from '@tanstack/react-query'
import { api } from './api'

// A cada 15 s, ao voltar o foco e ao voltar a rede; erro não é repetido sozinho.
// Com a aba oculta ou sem interação (features/auth/idle.ts), nada disso acontece: renovaria a sessão sem a pessoa.
export const live = {
  refetchInterval: 15_000,
  refetchOnWindowFocus: 'always',
  refetchOnReconnect: () => focusManager.isFocused(),
  retry: false,
} as const

export const meQuery = queryOptions({
  ...live,
  queryKey: ['me'],
  // Falha lança ApiProblem: aqui `data` sempre existe.
  queryFn: async ({ signal }) => (await api.GET('/me', { signal })).data!,
})

export const walletsQuery = queryOptions({
  ...live,
  queryKey: ['wallets'],
  queryFn: async ({ signal }) => (await api.GET('/wallets', { signal })).data!.items,
})
