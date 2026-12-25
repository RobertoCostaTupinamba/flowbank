// Todas as telas já estão registradas: cada frente edita só a sua pasta em features/.
import { ErrorScreen, Layout, NotFoundScreen } from '@flowbank/shared/components'
import type { RouteObject } from 'react-router'
import { DashboardScreen } from './features/dashboard/DashboardScreen'
import { DepositScreen } from './features/deposits/DepositScreen'
import { DepositsScreen } from './features/deposits/DepositsScreen'
import { LogoutButton } from './features/auth/LogoutButton'
import { SessionGate } from './features/auth/SessionGate'
import { NotificationsBadge } from './features/notifications/NotificationsBadge'
import { PendingNotice } from './pending/PendingNotice'
import { LimitScreen } from './features/limits/LimitScreen'
import { LoginCodeScreen } from './features/auth/LoginCodeScreen'
import { LoginScreen } from './features/auth/LoginScreen'
import { NewDepositScreen } from './features/deposits/NewDepositScreen'
import { NotificationsScreen } from './features/notifications/NotificationsScreen'
import { RegisterScreen } from './features/auth/RegisterScreen'
import { RequestReversalScreen } from './features/reversals/RequestReversalScreen'
import { ReversalsScreen } from './features/reversals/ReversalsScreen'
import { SecondFactorScreen } from './features/security/SecondFactorScreen'
import { SecurityScreen } from './features/security/SecurityScreen'
import { StatementScreen } from './features/statement/StatementScreen'
import { TransactionScreen } from './features/transactions/TransactionScreen'
import { TransactionsScreen } from './features/transactions/TransactionsScreen'
import { TransferScreen } from './features/transfers/TransferScreen'
import { WalletScreen } from './features/wallets/WalletScreen'
import { WalletsScreen } from './features/wallets/WalletsScreen'

const links = [
  { to: '/', label: 'Visão geral' },
  { to: '/carteiras', label: 'Carteiras' },
  { to: '/transferir', label: 'Transferir' },
  { to: '/depositos', label: 'Depósitos' },
  { to: '/transacoes', label: 'Histórico' },
  { to: '/avisos', label: 'Avisos' },
  { to: '/seguranca', label: 'Segurança' },
]

export const routes: RouteObject[] = [
  {
    element: <Layout name="FlowBank" />,
    errorElement: <ErrorScreen />,
    children: [
      { path: '/entrar', element: <LoginScreen /> },
      { path: '/entrar/codigo', element: <LoginCodeScreen /> },
      { path: '/cadastro', element: <RegisterScreen /> },
      { path: '*', element: <NotFoundScreen /> },
    ],
  },
  {
    element: (
      <SessionGate>
        <Layout
          name="FlowBank"
          links={links}
          notice={<PendingNotice />}
          actions={
            <>
              <NotificationsBadge />
              <LogoutButton />
            </>
          }
        />
      </SessionGate>
    ),
    errorElement: <ErrorScreen />,
    children: [
      { path: '/', element: <DashboardScreen /> },
      { path: '/seguranca', element: <SecurityScreen /> },
      { path: '/seguranca/segundo-fator', element: <SecondFactorScreen /> },
      { path: '/carteiras', element: <WalletsScreen /> },
      { path: '/carteiras/:walletId', element: <WalletScreen /> },
      { path: '/carteiras/:walletId/extrato', element: <StatementScreen /> },
      { path: '/depositos', element: <DepositsScreen /> },
      { path: '/depositos/novo', element: <NewDepositScreen /> },
      { path: '/depositos/:depositId', element: <DepositScreen /> },
      { path: '/transferir', element: <TransferScreen /> },
      { path: '/transacoes', element: <TransactionsScreen /> },
      { path: '/transacoes/:transactionId', element: <TransactionScreen /> },
      { path: '/avisos', element: <NotificationsScreen /> },
      { path: '/estornos', element: <ReversalsScreen /> },
      { path: '/transacoes/:transactionId/estorno', element: <RequestReversalScreen /> },
      { path: '/limite', element: <LimitScreen /> },
    ],
  },
]
