import { http, HttpResponse } from 'msw'
import type { components } from '../../schema'

type S = components['schemas']

export const wallet = {
  id: '019b5170-0a00-7000-8000-000000000001',
  name: 'Principal',
  balance_cents: 123456,
  frozen: false,
  created_at: '2026-12-20T12:00:00Z',
} satisfies S['Wallet']

export const handlers = [
  http.get('*/v1/wallets', () => HttpResponse.json({ items: [wallet] })),
  http.post('*/v1/wallets', () => HttpResponse.json({ ...wallet, balance_cents: 0 }, { status: 201 })),
  http.get('*/v1/wallets/:walletId', () => HttpResponse.json(wallet)),
  http.get('*/v1/recipients/:walletId', () =>
    HttpResponse.json({ wallet_id: '019b5170-0a00-7000-8000-000000000002', display_name: 'Bruno Fictício' }),
  ),
]
