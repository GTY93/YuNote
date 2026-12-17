import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

// During development the Go API is expected on 127.0.0.1:8098.
export default defineConfig({
  plugins: [vue()],
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    target: 'es2020',
    sourcemap: false,
  },
  server: {
    host: '127.0.0.1',
    port: 5173,
    proxy: {
      '/api': { target: 'http://127.0.0.1:8098', changeOrigin: false },
    },
  },
})
