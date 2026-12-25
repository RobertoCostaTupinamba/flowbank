// Operações enviadas e ainda sem resultado: uma entrada por operação, com a pessoa e a chave no nome,
// para duas abas nunca apagarem uma a da outra. Conteúdo ilegível é ignorado, sem afetar as demais.
import type { ApiProblem } from '@flowbank/shared/problem'
import type { components } from '../schema'

export type Intent =
  | { route: '/transfers'; body: components['schemas']['TransferInput'] }
  | { route: '/deposits'; body: { wallet_id: string; amount_cents: number } }
  | { route: `/transactions/${string}/reversal-requests`; body: { reason: string } }
// `sentAt` só é mostrado; quem identifica cada envio é `attempt`.
export type Pending = { key: string; sentAt: number; attempt: string } & Intent

// Outra aba encerrou a operação, ou o corpo guardado não é o da tela.
export class StoredChanged extends Error {
  override name = 'StoredChanged'
}

const prefix = (userId: string) => `flowbank.pending.${userId}.`
const listeners = new Set<() => void>()
const changed = () => listeners.forEach((listener) => listener())

const UUID = '[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}'
const uuid = new RegExp(`^${UUID}$`, 'i')
const reversalRoute = new RegExp(`^/transactions/${UUID}/reversal-requests$`, 'i')
const isUuid = (value: unknown) => typeof value === 'string' && uuid.test(value)
const isCents = (value: unknown, max: number) => Number.isSafeInteger(value) && Number(value) > 0 && Number(value) <= max
const isText = (value: unknown, max: number) => typeof value === 'string' && [...value].length <= max

function isPending(value: unknown): value is Pending {
  if (typeof value !== 'object' || value === null) return false
  const { key, route, body, sentAt, attempt } = value as Record<string, unknown>
  if (!isUuid(key) || typeof attempt !== 'string' || typeof route !== 'string') return false
  if (typeof sentAt !== 'number' || Number.isNaN(new Date(sentAt).getTime())) return false
  if (typeof body !== 'object' || body === null) return false
  const b = body as Record<string, unknown>
  if (route === '/transfers')
    return (
      isUuid(b.source_wallet_id) &&
      isUuid(b.destination_wallet_id) &&
      isCents(b.amount_cents, 100_000_000) &&
      (b.description === undefined || b.description === null || isText(b.description, 140))
    )
  if (route === '/deposits') return isUuid(b.wallet_id) && isCents(b.amount_cents, 1_000_000)
  return reversalRoute.test(route) && isText(b.reason, 500) && b.reason !== ''
}

// Lança se o navegador não deixar ler.
function read(userId: string, key: string): Pending | undefined {
  const text = localStorage.getItem(prefix(userId) + key)
  try {
    const value: unknown = JSON.parse(text ?? 'null')
    return isPending(value) && value.key === key ? value : undefined
  } catch {
    return undefined
  }
}

export function findPending(userId: string, key: string): Pending | undefined {
  try {
    return read(userId, key)
  } catch {
    return undefined
  }
}

export function listPending(userId: string): Pending[] {
  try {
    return Object.keys(localStorage)
      .filter((name) => name.startsWith(prefix(userId)))
      .map((name) => read(userId, name.slice(prefix(userId).length)))
      .filter((pending) => pending !== undefined)
      .sort((a, b) => a.sentAt - b.sentAt)
  } catch {
    return []
  }
}

function write(userId: string, pending: Pending): void {
  localStorage.setItem(prefix(userId) + pending.key, JSON.stringify(pending))
  seen.set(pending.key, { attempt: pending.attempt, at: performance.now() })
  changed()
}

// Lança se não puder guardar, ou se guardaria algo que não saberia ler: sem a chave guardada, nada é enviado.
export function createPending(userId: string, intent: Intent): Pending {
  const pending = { ...intent, key: crypto.randomUUID(), sentAt: Date.now(), attempt: crypto.randomUUID() } as Pending
  if (!isPending(pending)) throw new TypeError('pedido inválido')
  write(userId, pending)
  return pending
}

export const sameRequest = (a: Pending | undefined, b: Pending) =>
  a !== undefined && a.route === b.route && JSON.stringify(a.body) === JSON.stringify(b.body)

// Antes de cada envio. Só a hora e a identificação do envio mudam: o corpo guardado nunca é sobrescrito.
export function markSent(userId: string, pending: Pending): string {
  const stored = read(userId, pending.key)
  if (!stored || !sameRequest(stored, pending)) throw new StoredChanged()
  const attempt = crypto.randomUUID()
  write(userId, { ...stored, sentAt: Date.now(), attempt })
  return attempt
}

export function removePending(userId: string, key: string): void {
  try {
    localStorage.removeItem(prefix(userId) + key)
  } catch {
    // Se não apagar, a consulta pela chave encontra o resultado na próxima vez.
  }
  changed()
}

// Recusas definitivas, só na memória desta página: quem saiu da tela do pedido vê o motivo no aviso.
const refusals = new Map<string, ApiProblem>()
export function refusePending(userId: string, key: string, problem: ApiProblem): void {
  refusals.set(key, problem)
  removePending(userId, key)
}
// Se outra aba guardou o pedido de novo, a recusa já não é a última palavra, nem depois que ele sair do navegador.
export function refusalOf(userId: string, key: string) {
  if (findPending(userId, key)) refusals.delete(key)
  return refusals.get(key)
}

// Quando esta página viu o envio mais recente, em performance.now(): o relógio do computador pode mudar.
// Para um envio de outra aba, ou de antes de abrir a página, conta de quando ele foi visto aqui.
const seen = new Map<string, { attempt?: string; at: number }>()
export function lastSendSeenAt(userId: string, key: string): number {
  const attempt = findPending(userId, key)?.attempt
  const known = seen.get(key)
  if (known && known.attempt === attempt) return known.at
  const at = performance.now()
  seen.set(key, { attempt, at })
  return at
}

// Chaves que uma tela aberta já acompanha: o aviso não as mostra de novo.
const claimed = new Set<string>()
export const isClaimed = (key: string) => claimed.has(key)
export function claim(key: string): () => void {
  claimed.add(key)
  changed()
  return () => {
    claimed.delete(key)
    changed()
  }
}

export function subscribe(listener: () => void): () => void {
  listeners.add(listener)
  window.addEventListener('storage', listener)
  return () => {
    listeners.delete(listener)
    window.removeEventListener('storage', listener)
  }
}

export const snapshot = (userId: string) => [...listPending(userId).map((p) => p.key), '|', ...claimed].join()
