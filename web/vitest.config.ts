import react from '@vitejs/plugin-react'
import { defineConfig } from 'vitest/config'

export default defineConfig({
  plugins: [react()],
  server: { fs: { allow: ['..'] } },
  test: {
    environment: 'jsdom',
    include: ['{app,admin,shared}/src/**/*.test.{ts,tsx}', 'scripts/*.test.js'],
    setupFiles: ['./vitest.setup.ts'],
    restoreMocks: true,
  },
})
