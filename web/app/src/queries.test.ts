import { QueryClient } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { setupServer } from 'msw/node'
import { afterAll, afterEach, beforeAll, expect, it } from 'vitest'
import { handlers } from './mocks/handlers'
import { meQuery, walletsQuery } from './queries'

const server = setupServer(...handlers)
beforeAll(() => server.listen({ onUnhandledFrame: 'error' }))
afterEach(() => server.resetHandlers())
afterAll(() => server.close())

it('têm as chaves combinadas e consultam a cada 15 s e ao voltar o foco', async () => {
  expect(meQuery.queryKey).toEqual(['me'])
  expect(walletsQuery.queryKey).toEqual(['wallets'])
  for (const query of [meQuery, walletsQuery])
    expect(query).toMatchObject({ refetchInterval: 15_000, refetchOnWindowFocus: 'always', retry: false })
  const client = new QueryClient()
  expect((await client.fetchQuery(meQuery)).display_name).toContain('Fict')
  expect((await client.fetchQuery(walletsQuery))[0]?.name).toBe('Principal')
})

it('não repetem sozinhas em erro', async () => {
  let calls = 0
  server.use(
    http.get('*/v1/me', () => {
      calls++
      return new HttpResponse(null, { status: 500 })
    }),
  )
  await expect(new QueryClient().fetchQuery(meQuery)).rejects.toMatchObject({ status: 500 })
  expect(calls).toBe(1)
})
