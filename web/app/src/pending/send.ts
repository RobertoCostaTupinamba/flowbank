// Envio com Idempotency-Key: a chave é guardada antes e a mesma serve a todas as repetições.
import { ApiProblem } from '@flowbank/shared/problem'
import { api } from '../api'
import type { components } from '../schema'
import { listPending, removePending, savePending, type Pending } from './store'

type S = components['schemas']
export type Result = S['Transaction'] | S['Deposit'] | S['ReversalRequest']

export class NotSaved extends Error {
  override name = 'NotSaved'
}

const RETRY_MS = [1000, 2000, 4000]

export const isUnknown = (problem: ApiProblem) => problem.code === 'no_response' || problem.status >= 500
export const isFinal = (problem: ApiProblem) =>
  [400, 404, 409, 422].includes(problem.status) || (problem.status === 403 && problem.code !== 'step_up_required')

// Outra pessoa entrou: o cookie já não é o de quem criou a pendência. Mesma chave de shared/session.
const otherUser = (userId: string) => {
  const current = localStorage.getItem('flowbank.user')
  return current !== null && current !== userId
}

async function post(pending: Pending): Promise<Result> {
  const header = { 'Idempotency-Key': pending.key }
  if (pending.route === '/transfers')
    return (await api.POST('/transfers', { params: { header }, body: pending.body })).data!
  if (pending.route === '/deposits') return (await api.POST('/deposits', { params: { header }, body: pending.body })).data!
  const transaction_id = pending.route.split('/')[2]!
  return (
    await api.POST('/transactions/{transaction_id}/reversal-requests', {
      params: { header, path: { transaction_id } },
      body: pending.body,
    })
  ).data!
}

async function attempt(userId: string, pending: Pending): Promise<Result> {
  let last: unknown
  for (let n = 0; ; n++) {
    try {
      savePending(userId, { ...pending, sentAt: Date.now() })
    } catch {
      // Numa repetição já houve envio: vale o resultado desconhecido dele.
      throw last ?? new NotSaved()
    }
    try {
      const result = await post(pending)
      removePending(userId, pending.key)
      return result
    } catch (error) {
      if (!(error instanceof ApiProblem)) throw error
      if (isFinal(error)) removePending(userId, pending.key)
      if (!isUnknown(error) || n === RETRY_MS.length) throw error
      last = error
      await new Promise((resolve) => setTimeout(resolve, RETRY_MS[n]))
      if (otherUser(userId)) throw error
    }
  }
}

const inFlight = new Map<string, Promise<Result>>()
export const sending = (key: string) => inFlight.get(key)

export function send(userId: string, pending: Pending): Promise<Result> {
  let running = inFlight.get(pending.key)
  if (!running) {
    running = attempt(userId, pending).finally(() => inFlight.delete(pending.key))
    inFlight.set(pending.key, running)
  }
  return running
}

export const lastSentAt = (userId: string, pending: Pending) =>
  listPending(userId).find((p) => p.key === pending.key)?.sentAt ?? pending.sentAt

export async function lookup(pending: Pending): Promise<Result | null> {
  const params = { query: { idempotency_key: pending.key } }
  const { data } =
    pending.route === '/transfers'
      ? await api.GET('/transactions', { params })
      : pending.route === '/deposits'
        ? await api.GET('/deposits', { params })
        : await api.GET('/reversal-requests', { params })
  return data!.items[0] ?? null
}
