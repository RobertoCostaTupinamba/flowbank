import createFetchClient from 'openapi-fetch'
import { ApiProblem, problemFrom } from './problem'

export const REQUEST_TIMEOUT_MS = 15_000

const isObject = (value: unknown) => typeof value === 'object' && value !== null && !Array.isArray(value)

// Toda chamada que não dá certo lança ApiProblem, menos o cancelamento de quem chamou (AbortError).
// `no_response` e todo 5xx são resultado desconhecido: o pedido pode ter sido executado.
export function createClient<Paths extends object>(baseUrl: string, timeoutMs = REQUEST_TIMEOUT_MS) {
  return createFetchClient<Paths>({
    baseUrl,
    fetch: async (request) => {
      const signal = AbortSignal.any([request.signal, AbortSignal.timeout(timeoutMs)])
      let response: Response
      try {
        const received = await globalThis.fetch(request, { signal })
        // O corpo é lido aqui para que corte e prazo também caiam no catch.
        const text = await received.text()
        if (received.ok && received.status !== 204 && !isObject(JSON.parse(text))) throw new SyntaxError()
        response = new Response(text || null, received)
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
