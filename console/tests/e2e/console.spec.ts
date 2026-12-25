import { test, expect, type Page } from '@playwright/test'
import { readFileSync, readdirSync } from 'node:fs'
import { join } from 'node:path'
import { TestRuntime } from './runtime'
const dev = 'http://127.0.0.1:5173'
const preview = 'http://127.0.0.1:4173'
const status = (page: Page, text: string) =>
  expect(page.getByRole('status').filter({ hasText: text })).toBeVisible()
const testButton = (page: Page) => page.getByRole('button', { name: 'Test connection' })
async function enter(page: Page, token: string) {
  await page.getByLabel('Owner token').fill(token)
  await testButton(page).click()
}
for (const base of [dev, preview]) {
  test('deep links and theme ' + base, async ({ page }) => {
    const apis: string[] = []
    page.on('request', (req) => {
      if (new URL(req.url()).pathname.startsWith('/v1/')) apis.push(req.url())
    })
    await page.goto(base)
    await expect(page).toHaveURL(base + '/overview')
    for (const [path, name] of Object.entries({
      overview: 'Overview',
      tasks: 'Tasks',
      workers: 'Workers',
      executions: 'Executions',
      observability: 'Observability',
      settings: 'Settings',
    })) {
      await page.getByRole('navigation').getByText(name).click()
      await expect(page).toHaveURL(base + '/' + path)
      await expect(page.getByRole('heading', { level: 1, name })).toBeVisible()
      await expect(page.locator('nav [aria-current=page]')).toHaveText(name)
    }
    await page.goBack()
    await expect(page.locator('h1')).toHaveText('Observability')
    await page.goForward()
    await expect(page.locator('h1')).toHaveText('Settings')
    for (const path of ['tasks', 'workers', 'executions']) {
      await page.goto(base + '/' + path + '/abc')
      await page.reload()
      if (path === 'tasks') {
        await expect(page.getByText('Connect a runtime')).toBeVisible()
        continue
      }
      await expect(page.locator('nav [aria-current=page]')).toHaveAttribute('href', '/' + path)
      if (path === 'workers') {
        await expect(page.getByLabel('Operator token')).toBeVisible()
        continue
      }
      await expect(page.getByText('Detail view unavailable')).toBeVisible()
      await page.getByRole('link', { name: /Back to/ }).click()
      await expect(page).toHaveURL(base + '/' + path)
    }
    await page.goto(base + '/unknown')
    await page.reload()
    await expect(page.getByText(/404 ·/)).toBeVisible()
    await page.setViewportSize({ width: 375, height: 812 })
    for (const theme of ['light', 'dark']) {
      const toggle = page.getByRole('button', { name: 'Switch to ' + theme + ' mode' })
      await toggle.focus()
      await page.keyboard.press('Enter')
      await page.reload()
      await expect(page.locator('html')).toHaveClass(theme === 'dark' ? 'dark' : '')
      const open = page.getByRole('button', { name: 'Open navigation' })
      await open.focus()
      await page.keyboard.press('Enter')
      const tasks = page.getByRole('dialog').getByText('Tasks')
      await tasks.focus()
      await page.keyboard.press('Enter')
      await expect(page.getByText('Connect a runtime')).toBeVisible()
      await expect(page.getByRole('dialog')).toHaveCount(0)
      expect(await page.evaluate(() => document.body.scrollWidth <= innerWidth)).toBe(true)
    }
    expect(apis).toHaveLength(0)
  })
}
test('real Runtime: Owner, invalid token, restart, privacy and proxy precedence', async ({
  page,
  request,
}) => {
  test.setTimeout(200000)
  const runtime = new TestRuntime()
  const marker = runtime.token
  let leak = false
  const requests: Promise<boolean>[] = []
  let probes = 0
  page.on('console', (msg) => {
    if (msg.text().includes(marker)) leak = true
  })
  page.on('pageerror', (err) => {
    if (err.message.includes(marker)) leak = true
  })
  page.on('request', (req) => {
    const u = new URL(req.url())
    if (u.href.includes(marker)) leak = true
    if (u.pathname.startsWith('/v1/')) {
      if (u.searchParams.get('limit') === '1') probes++
      requests.push(
        req.headersArray().then((headers) => {
          const auth = headers.filter((h) => h.name.toLowerCase() === 'authorization')
          return (
            req.method() === 'GET' &&
            [dev + '/v1/tasks?limit=1', dev + '/v1/tasks?limit=20'].includes(u.href) &&
            auth.length === 1 &&
            auth[0]?.value.startsWith('Bearer ') === true
          )
        }),
      )
    }
  })
  try {
    await runtime.prepare()
    for (const base of [dev, preview]) {
      const missing = await request.get(base + '/v1/no-such-api', {
        headers: { Authorization: 'Bearer ' + marker },
      })
      expect(missing.status()).toBe(404)
      expect(missing.headers()['content-type']).not.toContain('text/html')
    }
    await page.goto('/settings')
    const response = page.waitForResponse((r) => r.url() === dev + '/v1/tasks?limit=1')
    await enter(page, marker)
    await status(page, 'Connected')
    expect((await (await response).json()).tasks).toEqual([])
    await page.getByRole('navigation').getByText('Tasks').click()
    await expect(page.getByText('No tasks yet')).toBeVisible()
    await page.getByRole('navigation').getByText('Settings').click()
    const stored = await page.evaluate(async () =>
      JSON.stringify([
        localStorage,
        sessionStorage,
        await indexedDB.databases(),
        location.href,
        document.documentElement.outerHTML,
      ]),
    )
    expect(stored.includes(marker)).toBe(false)
    expect(await page.evaluate(() => indexedDB.databases())).toEqual([])
    await page.reload()
    await status(page, 'Disconnected')
    await expect(page.getByLabel('Owner token')).toHaveValue('')
    await enter(page, 'invalid-owner')
    await status(page, 'Unauthorized')
    await expect(page.getByRole('alert')).toContainText('401')
    await expect(page.getByLabel('Owner token')).toHaveValue('')
    await enter(page, marker)
    await status(page, 'Connected')
    await runtime.stop()
    await testButton(page).click()
    await status(page, 'Unavailable')
    await runtime.start()
    await page.getByRole('button', { name: 'Retry' }).click()
    await status(page, 'Connected')
    await page.getByRole('button', { name: 'Disconnect', exact: true }).click()
    await status(page, 'Disconnected')
    expect(probes).toBe(5)
    expect(requests.length).toBeGreaterThan(probes)
    expect((await Promise.all(requests)).every(Boolean)).toBe(true)
    for (const file of readdirSync('dist', { recursive: true, withFileTypes: true })) {
      if (file.isFile() && readFileSync(join(file.parentPath, file.name)).includes(marker))
        leak = true
    }
    expect(leak).toBe(false)
  } finally {
    test.info().annotations.push({ type: 'phase', description: runtime.stage })
    await runtime.dispose()
  }
})
test('switching confirmed targets invalidates delayed success and clears the old Owner', async ({
  page,
}) => {
  const A = 'https://a.example.test'
  const B = 'https://b.example.test'
  const targets: string[] = []
  let resume!: () => void
  const hold = new Promise<void>((r) => {
    resume = r
  })
  await page.route('https://*.example.test/**', async (route) => {
    const url = new URL(route.request().url())
    const headers = {
      'access-control-allow-origin': dev,
      'access-control-allow-headers': 'authorization',
    }
    if (route.request().method() === 'OPTIONS') {
      await route.fulfill({ status: 204, headers })
      return
    }
    targets.push(url.origin)
    if (url.origin === A) await hold
    await route
      .fulfill({
        status: url.origin === A ? 200 : 403,
        headers,
        json: url.origin === A ? { tasks: [] } : { error: 'forbidden' },
      })
      .catch(() => {})
  })
  const change = async (origin: string) => {
    await page.getByLabel('Service URL').fill(origin)
    await page.getByRole('button', { name: 'Save address' }).click()
    await page.getByRole('button', { name: 'Confirm address' }).click()
    await status(page, 'Disconnected')
  }
  await page.goto('/settings')
  await change(A)
  await page.reload()
  await expect(page.getByLabel('Service URL')).toHaveValue(A)
  await enter(page, 'owner-a')
  await expect.poll(() => targets.length).toBe(1)
  await change(B)
  await expect(page.getByLabel('Owner token')).toHaveValue('')
  await enter(page, 'owner-b')
  await status(page, 'Unauthorized')
  resume()
  await expect(page.getByRole('alert')).toContainText('403')
  expect(targets).toEqual([A, B])
  await page.reload()
  await expect(page.getByLabel('Service URL')).toHaveValue(B)
  await status(page, 'Disconnected')
})

test('a cancelled probe stays silent and a redirect never reaches its destination', async ({
  page,
}) => {
  let release!: () => void
  const gate = new Promise<void>((done) => {
    release = done
  })
  let probes = 0
  let forwarded = false
  await page.route(dev + '/v1/**', async (route) => {
    if (route.request().url().endsWith('/destination')) {
      forwarded = true
      return route.fulfill({ json: { tasks: [] } })
    }
    if (++probes === 1) {
      await gate
      return route.fulfill({ json: { tasks: [] } }).catch(() => {})
    }
    return route.fulfill({ status: 302, headers: { Location: '/v1/destination' } })
  })
  await page.goto('/settings')
  await enter(page, 'cancel-test')
  await expect.poll(() => probes).toBe(1)
  await page.getByRole('button', { name: 'Cancel' }).click()
  release()
  await status(page, 'Disconnected')
  await expect(page.getByRole('alert')).toHaveCount(0)
  await enter(page, 'redirect-test')
  await status(page, 'Unavailable')
  expect(probes).toBe(2)
  expect(forwarded).toBe(false)
})
