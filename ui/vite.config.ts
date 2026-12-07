import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

// The Go server embeds dist/ (see ui/embed.go). In development, run the Go
// server on :3001 and `npm run dev`; Vite proxies API calls to it.
export default defineConfig({
  plugins: [vue()],
  server: {
    proxy: {
      '/api': 'http://localhost:3001',
      '/healthz': 'http://localhost:3001',
    },
  },
  build: {
    outDir: 'dist',
    assetsDir: 'assets',
    target: 'es2022',
    sourcemap: false,
  },
})
