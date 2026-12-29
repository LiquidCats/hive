import { fileURLToPath, URL } from 'node:url'

import { defineConfig, type ProxyOptions } from 'vite'
import vue from '@vitejs/plugin-vue'
import vueDevTools from 'vite-plugin-vue-devtools'
import tailwindcss from '@tailwindcss/vite'

// Host is kept (no changeOrigin): the gateway's CrossOriginProtection falls back to Origin == Host when a browser
// omits Sec-Fetch-Site, and a rewritten Host (gateway:8080) would reject every same-origin POST.
const gateway: ProxyOptions = {
  target: process.env.GATEWAY_URL ?? 'http://localhost:8080',
}

// https://vite.dev/config/
export default defineConfig({
  plugins: [vue(), tailwindcss(), vueDevTools()],
  // Same-origin API in dev: the session cookie is SameSite=Strict and no CORS is needed.
  server: {
    allowedHosts: ['web.hive.orb.local'],
    proxy: { '/api': gateway },
  },
  resolve: {
    alias: {
      '@': fileURLToPath(new URL('./src', import.meta.url)),
    },
  },
})
