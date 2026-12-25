import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

export default defineConfig(({ command }) => ({
  plugins: [react(), tailwindcss()],
  // public/ só tem o service worker do MSW, que não vai para a compilação.
  publicDir: command === 'serve' ? 'public' : false,
  server: { port: 5173, strictPort: true, proxy: { '/v1': 'http://127.0.0.1:18080' } },
  // A CSP é default-src 'self': nada de data: nem de script embutido.
  build: { assetsInlineLimit: 0 },
}))
