import { defineConfig } from '@playwright/test'
import { dev, devPort, origin, previewPort, runtime } from './tests/e2e/ports'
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
    baseURL: dev,
    channel: process.env.CONSOLE_BROWSER_CHANNEL,
    trace: 'off',
    screenshot: 'off',
    video: 'off',
  },
  webServer: [devPort, previewPort].map((port) => ({
    command:
      'node node_modules/vite/bin/vite.js ' +
      (port === previewPort ? 'preview ' : '') +
      '--port ' +
      port +
      ' --strictPort',
    url: origin(port),
    timeout: 60000,
    reuseExistingServer: false,
    stderr: 'ignore' as const,
    env: {
      CONSOLE_PROXY_TARGET: runtime,
      VITE_TRACE_VIEWER_URL_TEMPLATE: 'https://trace.invalid/view/{trace_id}',
      CONSOLE_E2E_DSN: '',
      AGENTSCOPE_RUNTIME_TOKENS: '',
    },
  })),
})
