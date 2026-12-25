import { setupServer } from 'msw/node'
import { afterAll, beforeAll, expect, it } from 'vitest'
import { api } from './api'
import { handlers } from './mocks/handlers'

const server = setupServer(...handlers)
beforeAll(() => server.listen({ onUnhandledFrame: 'error' }))
afterAll(() => server.close())

it('o cliente da aplicação funciona em jsdom contra os handlers', async () => {
  const { data } = await api.GET('/me')
  expect(data?.display_name).toContain('Fict')
})
