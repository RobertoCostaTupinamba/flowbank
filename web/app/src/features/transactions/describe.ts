import type { components } from '../../schema'

type Transaction = components['schemas']['Transaction']

export const typeText: Record<components['schemas']['TransactionType'], string> = {
  deposit: 'Depósito',
  transfer: 'Transferência',
  reversal: 'Estorno',
}

export const statusText: Record<components['schemas']['TransactionStatus'], string> = {
  completed: 'Concluída',
  rejected: 'Recusada',
}

// Com quem foi e para que lado. Entre carteiras próprias, e quando recusada, o dinheiro não entrou nem saiu.
export function describe({ source, destination, status }: Transaction) {
  const out = source.kind === 'own_wallet'
  const between = out && destination.kind === 'own_wallet'
  return {
    title: between ? `${source.label} para ${destination.label}` : out ? destination.label : source.label,
    direction: between || status === 'rejected' ? undefined : out ? ('out' as const) : ('in' as const),
  }
}
