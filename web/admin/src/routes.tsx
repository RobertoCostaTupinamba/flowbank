// Todas as telas já estão registradas: cada frente edita só a sua pasta em features/.
import { ErrorScreen, Layout, NotFoundScreen } from '@flowbank/shared/components'
import type { RouteObject } from 'react-router'
import { AccountScreen } from './features/account/AccountScreen'
import { ActionsScreen } from './features/actions/ActionsScreen'
import { AlertsScreen } from './features/alerts/AlertsScreen'
import { CustomerScreen } from './features/customers/CustomerScreen'
import { CustomersScreen } from './features/customers/CustomersScreen'
import { DepositsScreen } from './features/deposits/DepositsScreen'
import { LoginCodeScreen } from './features/auth/LoginCodeScreen'
import { LoginScreen } from './features/auth/LoginScreen'
import { ReversalsScreen } from './features/reversals/ReversalsScreen'
import { SystemStatusScreen } from './features/system/SystemStatusScreen'

const title = 'Administração FlowBank'

const links = [
  { to: '/', label: 'Situação' },
  { to: '/clientes', label: 'Clientes' },
  { to: '/depositos', label: 'Depósitos' },
  { to: '/atos', label: 'Atos' },
  { to: '/estornos', label: 'Estornos' },
  { to: '/alertas', label: 'Alertas' },
  { to: '/conta', label: 'Minha conta' },
]

export const routes: RouteObject[] = [
  {
    element: <Layout name="FlowBank Administração" titleSuffix={title} />,
    errorElement: <ErrorScreen titleSuffix={title} />,
    children: [
      { path: '/entrar', element: <LoginScreen /> },
      { path: '/entrar/codigo', element: <LoginCodeScreen /> },
      { path: '*', element: <NotFoundScreen /> },
    ],
  },
  {
    element: <Layout name="FlowBank Administração" titleSuffix={title} links={links} />,
    errorElement: <ErrorScreen titleSuffix={title} />,
    children: [
      { path: '/', element: <SystemStatusScreen /> },
      { path: '/conta', element: <AccountScreen /> },
      { path: '/clientes', element: <CustomersScreen /> },
      { path: '/clientes/:userId', element: <CustomerScreen /> },
      { path: '/depositos', element: <DepositsScreen /> },
      { path: '/atos', element: <ActionsScreen /> },
      { path: '/estornos', element: <ReversalsScreen /> },
      { path: '/alertas', element: <AlertsScreen /> },
    ],
  },
]
