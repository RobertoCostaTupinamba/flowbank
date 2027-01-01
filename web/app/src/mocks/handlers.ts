// Os dados de cada assunto ficam em features/<pasta>/mocks.ts.
import { handlers as auth } from '../features/auth/mocks'
import { handlers as security } from '../features/security/mocks'
import { handlers as wallets } from '../features/wallets/mocks'
import { handlers as dashboard } from '../features/dashboard/mocks'
import { handlers as deposits } from '../features/deposits/mocks'
import { handlers as transfers } from '../features/transfers/mocks'
import { handlers as transactions } from '../features/transactions/mocks'
import { handlers as statement } from '../features/statement/mocks'
import { handlers as notifications } from '../features/notifications/mocks'
import { handlers as reversals } from '../features/reversals/mocks'
import { handlers as limits } from '../features/limits/mocks'

export const handlers = [
  ...auth,
  ...security,
  ...wallets,
  ...dashboard,
  ...deposits,
  ...transfers,
  ...transactions,
  ...statement,
  ...notifications,
  ...reversals,
  ...limits,
]
