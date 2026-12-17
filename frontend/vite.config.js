import { defineConfig } from 'vite'
import { svelte } from '@sveltejs/vite-plugin-svelte'

const backend = process.env.SEEDRLIKE_BACKEND || 'http://localhost:3000'
export default defineConfig({
  base: '/workspace-assets/',
  plugins: [svelte()],
  build: { outDir: 'dist', emptyOutDir: true },
  server: {
    proxy: {
      '/ui-api': { target: backend, rewrite: path => path.slice(7) || '/' },
      '/ws': { target: backend, ws: true },
      '/media': { target: backend },
    },
  },
})
