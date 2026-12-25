import { fileURLToPath, URL } from 'node:url'
import { loadEnv } from 'vite'
import { defineConfig } from 'vitest/config'
import react from '@vitejs/plugin-react'
import tailwind from '@tailwindcss/vite'
export default defineConfig(({ mode, command }) => {
  const target =
    loadEnv(mode, process.cwd(), 'CONSOLE_PROXY_').CONSOLE_PROXY_TARGET || 'http://127.0.0.1:8080'
  const url = new URL(target)
  if (
    !(
      url.protocol === 'https:' ||
      (url.protocol === 'http:' && /^(localhost|127(?:\.\d+){3}|\[::1\])$/.test(url.hostname))
    ) ||
    url.href !== url.origin + '/'
  )
    throw Error('Expected a Runtime origin')
  const proxy = {
    '^/health/(?:live|ready)$': { target: url.origin, changeOrigin: true, followRedirects: false },
    '^/v1(?:/|\\?|$)': { target: url.origin, changeOrigin: true, followRedirects: false },
  }
  return {
    plugins: [react(), tailwind()],
    build: {
      rollupOptions: {
        output: {
          manualChunks: {
            framework: ['react', 'react-dom', 'react-router-dom'],
            validation: ['zod'],
          },
        },
      },
    },
    resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },
    define: { __DEV_PROXY__: JSON.stringify(command === 'serve' ? url.origin : null) },
    server: { host: '127.0.0.1', proxy },
    preview: { host: '127.0.0.1', proxy },
    test: {
      environment: 'jsdom',
      setupFiles: ['./src/test/setup.ts'],
      include: ['src/**/*.test.{ts,tsx}'],
      restoreMocks: true,
    },
  }
})
