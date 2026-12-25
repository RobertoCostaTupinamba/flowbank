import createFetchClient from 'openapi-fetch'
import { ApiProblem, problemFrom } from './problem'

export const REQUEST_TIMEOUT_MS = 15_000

// Toda chamada que não dá certo lança ApiProblem. `no_response` quer dizer resultado desconhecido:
// o pedido pode ter sido executado.
export function createClient<Paths extends object>(baseUrl: string, timeoutMs = REQUEST_TIMEOUT_MS) {
  return createFetchClient<Paths>({
    baseUrl,
    fetch: async (request) => {
      const signal = AbortSignal.any([request.signal, AbortSignal.timeout(timeoutMs)])
      let response: Response
      try {
        response = await globalThis.fetch(request, { signal })
      } catch (error) {
        if (request.signal.aborted) throw error
        throw new ApiProblem({
          code: 'no_response',
          status: 0,
          title: 'Sem resposta do servidor. Confira antes de repetir a operação.',
        })
      }
      if (!response.ok) throw await problemFrom(response)
      return response
    },
  })
}
