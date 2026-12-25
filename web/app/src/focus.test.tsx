import { QueryClientProvider, useQuery } from '@tanstack/react-query'
import { act, render } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { api } from './api'
import { queryClient } from './App'
import { meQuery, walletsQuery } from './queries'

const walletId = '019b5170-0a00-7000-8000-000000000002'

// Como uma tela monta: duas consultas vivas e a de destinatário, avulsa (conta tentativas no servidor).
function Screen() {
  useQuery(meQuery)
  useQuery(walletsQuery)
  useQuery({
    queryKey: ['recipient', walletId],
    queryFn: async () => (await api.GET('/recipients/{wallet_id}', { params: { path: { wallet_id: walletId } } })).data!,
  })
  return null
}

afterEach(() => {
  queryClient.clear()
  vi.useRealTimers()
})

it('atualiza as consultas de tela aos 15 s, no foco e na volta da aba, sem repetir o destinatário', async () => {
  vi.useFakeTimers()
  const calls: Record<string, number> = { me: 0, wallets: 0, recipients: 0 }
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (request) => {
    const name = new URL((request as Request).url).pathname.split('/')[2]!
    calls[name]!++
    return Response.json({ items: [] })
  })
  const step = (event: () => void) =>
    act(async () => {
      event()
      await vi.advanceTimersByTimeAsync(10)
    })
  const counts = () => [calls.me, calls.wallets, calls.recipients]
  render(
    <QueryClientProvider client={queryClient}>
      <Screen />
    </QueryClientProvider>,
  )
  await step(() => {})
  expect(counts()).toEqual([1, 1, 1])

  await act(() => vi.advanceTimersByTimeAsync(15_000))
  expect(counts()).toEqual([2, 2, 1])

  // Outra janela ao lado: a aba nunca ficou oculta.
  await step(() => {
    window.dispatchEvent(new Event('blur'))
    window.dispatchEvent(new Event('focus'))
  })
  expect(counts()).toEqual([3, 3, 1])

  // Voltar pela aba dispara os dois eventos, em tarefas distintas: a primeira resposta já chegou.
  const visibility = vi.spyOn(document, 'visibilityState', 'get')
  const show = (state: DocumentVisibilityState) => {
    visibility.mockReturnValue(state)
    document.dispatchEvent(new Event('visibilitychange', { bubbles: true }))
  }
  await step(() => show('hidden'))
  await step(() => show('visible'))
  await step(() => window.dispatchEvent(new Event('focus')))
  expect(counts()).toEqual([4, 4, 1])

  // Saiu de novo sem ocultar a aba: o foco volta a atualizar.
  await step(() => window.dispatchEvent(new Event('blur')))
  await step(() => window.dispatchEvent(new Event('focus')))
  expect(counts()).toEqual([5, 5, 1])

  await step(() => window.dispatchEvent(new Event('offline')))
  await step(() => window.dispatchEvent(new Event('online')))
  expect(counts()).toEqual([6, 6, 1])
})
