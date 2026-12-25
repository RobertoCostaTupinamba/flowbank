import { render } from '@testing-library/react'
import { setupServer } from 'msw/node'
import { afterAll, beforeAll, expect, it, vi } from 'vitest'
import { App } from './App'
import { handlers } from './mocks/handlers'

const server = setupServer(...handlers)
beforeAll(() => server.listen({ onUnhandledFrame: 'error' }))
afterAll(() => server.close())

it('recarrega quando outra aba troca de usuário', () => {
  const reload = vi.fn()
  const { unmount } = render(<App reload={reload} />)
  window.dispatchEvent(new StorageEvent('storage', { key: 'flowbank.user' }))
  expect(reload).toHaveBeenCalledOnce()
  unmount()
})
