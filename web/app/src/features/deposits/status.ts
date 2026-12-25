import type { components } from '../../schema'

export const statusText: Record<components['schemas']['DepositStatus'], string> = {
  requested: 'Preparando o pagamento',
  awaiting_payment: 'Aguardando pagamento',
  credited: 'Creditado',
  declined: 'Pagamento recusado',
  expired: 'Vencido',
  under_review: 'Em análise',
  closed: 'Encerrado',
}
