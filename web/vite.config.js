import { defineConfig } from 'vite'
import preact from '@preact/preset-vite'

export default defineConfig({
  define: { __BUILD__: JSON.stringify(new Date().toISOString().slice(5, 16).replace('T', ' ')) },
  plugins: [preact()],
  server: {
    host: true,
    proxy: { '/api': 'http://localhost:8060' }
  }
})
