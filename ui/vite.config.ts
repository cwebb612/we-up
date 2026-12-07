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
    // Keep dist/.gitkeep: Go's //go:embed fails on an empty folder. The
    // npm build script removes old output before Vite writes the new one.
    emptyOutDir: false,
    assetsDir: 'assets',
    target: 'es2022',
    sourcemap: false,
  },
})
