import type { components } from '../schema'

export const rejectionText: Record<components['schemas']['RejectionCode'], string> = {
  insufficient_funds: 'Saldo insuficiente.',
  daily_limit_exceeded: 'Passaria do limite diário.',
  wallet_frozen: 'A carteira de origem está bloqueada.',
}
