// Os dados de cada assunto ficam em features/<pasta>/mocks.ts.
import { handlers as auth } from '../features/auth/mocks'
import { handlers as account } from '../features/account/mocks'
import { handlers as customers } from '../features/customers/mocks'
import { handlers as deposits } from '../features/deposits/mocks'
import { handlers as actions } from '../features/actions/mocks'
import { handlers as reversals } from '../features/reversals/mocks'
import { handlers as alerts } from '../features/alerts/mocks'
import { handlers as system } from '../features/system/mocks'

export const handlers = [...auth, ...account, ...customers, ...deposits, ...actions, ...reversals, ...alerts, ...system]
