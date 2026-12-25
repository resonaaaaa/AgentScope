import { defineConfig } from '@playwright/test'
const host = 'http://127.0.0.1'
export default defineConfig({
  preserveOutput: 'never',
  testDir: './tests/e2e',
  workers: 1,
  retries: 0,
  timeout: 60000,
  expect: { timeout: 9000 },
  reporter: './tests/e2e/reporter.ts',
  use: {
    actionTimeout: 12000,
    baseURL: host + ':5173',
    channel: process.env.CONSOLE_BROWSER_CHANNEL,
    trace: 'off',
    screenshot: 'off',
    video: 'off',
  },
  webServer: [5173, 4173].map((port) => ({
    command:
      'node node_modules/vite/bin/vite.js ' +
      (port === 4173 ? 'preview ' : '') +
      '--port ' +
      port +
      ' --strictPort',
    url: host + ':' + port,
    timeout: 60000,
    reuseExistingServer: false,
    stderr: 'ignore' as const,
    env: {
      CONSOLE_PROXY_TARGET: host + ':8080',
      CONSOLE_E2E_DSN: '',
      AGENTSCOPE_RUNTIME_TOKENS: '',
    },
  })),
})
