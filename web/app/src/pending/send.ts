// Envio com Idempotency-Key: a chave é guardada antes e a mesma serve a todas as repetições.
import { ApiProblem } from '@flowbank/shared/problem'
import { api } from '../api'
import type { components } from '../schema'
import { confirmOwner, currentSession, openSession, sessionEnded } from './session'
import { findPending, markSent, refusePending, removePending, StoredChanged, type Pending } from './store'

type S = components['schemas']
export type Result = S['Transaction'] | S['Deposit'] | S['ReversalRequest']

export class NotSaved extends Error {
  override name = 'NotSaved'
}

const RETRY_MS = [1000, 2000, 4000]

export const isUnknown = (problem: ApiProblem) => problem.code === 'no_response' || problem.status >= 500
export const isFinal = (problem: ApiProblem) =>
  [400, 404, 409, 422].includes(problem.status) || (problem.status === 403 && problem.code !== 'step_up_required')

// Só o registro que a tela sabe mostrar prova o resultado; qualquer outra resposta boa é resultado desconhecido.
function asResult(route: Pending['route'], data: unknown): Result {
  const r = (data ?? {}) as Record<string, unknown>
  const label = (party: unknown) => typeof (party as { label?: unknown } | null | undefined)?.label === 'string'
  if (
    typeof r.id === 'string' &&
    typeof r.status === 'string' &&
    Number.isSafeInteger(r.amount_cents) &&
    typeof r.created_at === 'string' &&
    !Number.isNaN(Date.parse(r.created_at)) &&
    (route !== '/transfers' || (label(r.source) && label(r.destination)))
  )
    return data as Result
  throw new ApiProblem({ code: 'no_response', status: 0, title: 'O servidor respondeu algo que não esperávamos.' })
}

async function post(pending: Pending): Promise<Result> {
  const header = { 'Idempotency-Key': pending.key }
  const { data, response } =
    pending.route === '/transfers'
      ? await api.POST('/transfers', { params: { header }, body: pending.body })
      : pending.route === '/deposits'
        ? await api.POST('/deposits', { params: { header }, body: pending.body })
        : await api.POST('/transactions/{transaction_id}/reversal-requests', {
            params: { header, path: { transaction_id: pending.route.split('/')[2]! } },
            body: pending.body,
          })
  return asResult(pending.route, response.status === (pending.route === '/deposits' ? 202 : 201) ? data : null)
}

async function attempts(userId: string, pending: Pending): Promise<Result> {
  const { key } = pending
  const alive = openSession(userId)
  let last: ApiProblem | undefined
  for (let n = 0; ; n++) {
    if (!alive()) throw sessionEnded()
    let sent: string
    try {
      sent = markSent(userId, pending)
    } catch (error) {
      // Sem poder gravar numa repetição, vale o resultado desconhecido do envio anterior.
      throw error instanceof StoredChanged ? error : (last ?? new NotSaved())
    }
    try {
      const result = await post(pending)
      if (!alive()) throw sessionEnded()
      removePending(userId, key)
      return result
    } catch (error) {
      if (!(error instanceof ApiProblem)) throw error
      last = error
    }
    if (isFinal(last)) {
      await confirmOwner(userId, alive)
      // Outra aba enviou de novo a mesma chave depois deste envio: a recusa já não é a última palavra.
      if (findPending(userId, key)?.attempt !== sent) throw new StoredChanged()
      refusePending(userId, key, last)
      throw last
    }
    if (!isUnknown(last) || n === RETRY_MS.length) throw last
    await new Promise((resolve) => setTimeout(resolve, RETRY_MS[n]))
  }
}

// Por sessão: quem entra de novo não acompanha o envio da sessão anterior, consulta.
const inFlight = new Map<string, Promise<Result>>()
const flight = (userId: string, { route, key }: Pending) => [currentSession(), userId, route, key].join()
export const isSending = (userId: string, pending: Pending) => inFlight.has(flight(userId, pending))

export function send(userId: string, pending: Pending): Promise<Result> {
  const id = flight(userId, pending)
  let running = inFlight.get(id)
  if (!running) {
    running = attempts(userId, pending).finally(() => inFlight.delete(id))
    inFlight.set(id, running)
  }
  return running
}

export async function lookup({ route, key }: Pending): Promise<Result | null> {
  const params = { query: { idempotency_key: key } }
  const { data } =
    route === '/transfers'
      ? await api.GET('/transactions', { params })
      : route === '/deposits'
        ? await api.GET('/deposits', { params })
        : await api.GET('/reversal-requests', { params })
  const items: unknown = data?.items
  return Array.isArray(items) && items.length === 0 ? null : asResult(route, Array.isArray(items) ? items[0] : null)
}
