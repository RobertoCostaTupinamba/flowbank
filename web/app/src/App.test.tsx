import { render } from '@testing-library/react'
import { expect, it, vi } from 'vitest'
import { App } from './App'

it('recarrega quando outra aba troca de usuário', () => {
  const reload = vi.fn()
  const { unmount } = render(<App reload={reload} />)
  window.dispatchEvent(new StorageEvent('storage', { key: 'flowbank.user' }))
  expect(reload).toHaveBeenCalledOnce()
  unmount()
})
