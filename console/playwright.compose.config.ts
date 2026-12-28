import { defineConfig } from '@playwright/test'

// Run separately against the already provisioned, loopback-only deployment.
export default defineConfig({
  testDir: './tests/compose',
  reporter: './tests/e2e/reporter.ts',
  workers: 1,
  timeout: 120000,
  expect: { timeout: 15000 },
  use: {
    channel: process.env.CONSOLE_BROWSER_CHANNEL,
    locale: 'en-US',
    trace: 'off',
    screenshot: 'off',
    video: 'off',
  },
})
