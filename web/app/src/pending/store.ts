// Operações enviadas e ainda sem resultado, por pessoa. Conteúdo ilegível é ignorado.
import type { components } from '../schema'

export type Pending = { key: string; sentAt: number } & (
  | { route: '/transfers'; body: components['schemas']['TransferInput'] }
  | { route: '/deposits'; body: { wallet_id: string; amount_cents: number } }
  | { route: `/transactions/${string}/reversal-requests`; body: { reason: string } }
)

const storageKey = (userId: string) => `flowbank.pending.${userId}`
const listeners = new Set<() => void>()
const changed = () => listeners.forEach((listener) => listener())

function isPending(value: unknown): value is Pending {
  if (typeof value !== 'object' || value === null) return false
  const { key, route, body, sentAt } = value as Record<string, unknown>
  if (typeof key !== 'string' || typeof route !== 'string' || typeof sentAt !== 'number') return false
  if (typeof body !== 'object' || body === null) return false
  if (route === '/transfers' || route === '/deposits') return Number.isSafeInteger((body as { amount_cents?: unknown }).amount_cents)
  return /^\/transactions\/[^/]+\/reversal-requests$/.test(route)
}

export function listPending(userId: string): Pending[] {
  try {
    const list: unknown = JSON.parse(localStorage.getItem(storageKey(userId)) ?? '[]')
    return Array.isArray(list) ? list.filter(isPending) : []
  } catch {
    return []
  }
}

// Lança se o navegador não deixar ler ou gravar: sem a chave guardada, nada é enviado.
export function savePending(userId: string, pending: Pending): void {
  localStorage.getItem(storageKey(userId))
  const others = listPending(userId).filter((p) => p.key !== pending.key)
  localStorage.setItem(storageKey(userId), JSON.stringify([...others, pending]))
  changed()
}

export function removePending(userId: string, key: string): void {
  try {
    localStorage.setItem(storageKey(userId), JSON.stringify(listPending(userId).filter((p) => p.key !== key)))
  } catch {
    // Se não apagar, a consulta pela chave encontra o resultado na próxima vez.
  }
  changed()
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

export function snapshot(userId: string): string {
  let stored = ''
  try {
    stored = localStorage.getItem(storageKey(userId)) ?? ''
  } catch {
    // bloqueado
  }
  return `${stored}|${[...claimed].join()}`
}
