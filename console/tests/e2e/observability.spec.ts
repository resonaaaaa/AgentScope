import { test, expect } from '@playwright/test'
import { TestRuntime } from './runtime'

import { runtime } from './ports'
const adminRoot = runtime + '/v1/admin'

test('Observability health, snapshot, permission isolation and trace lookup', async ({
  page,
  request,
}) => {
  test.setTimeout(120000)
  const rt = new TestRuntime()
  try {
    await rt.prepare()
    rt.launch(0)

    // M5-V42: Owner token rejected with 401 on observability endpoints; Operator session succeeds.
    const ownerRes = await request.get(`${adminRoot}/observability/health`, {
      headers: { Authorization: `Bearer ${rt.token}` },
    })
    expect(ownerRes.status()).toBe(401)

    const sessionRes = await request.get(`${adminRoot}/session`, {
      headers: { Authorization: `Bearer ${rt.operatorRead}` },
    })
    expect(sessionRes.status()).toBe(200)
    const sessionBody = await sessionRes.json()
    expect(sessionBody.permissions).toContain('observability:read')

    const healthRes = await request.get(`${adminRoot}/observability/health`, {
      headers: { Authorization: `Bearer ${rt.operatorRead}` },
    })
    expect(healthRes.status()).toBe(200)
    const healthBody = await healthRes.json()
    expect(healthBody.components.mysql.status).toBe('healthy')
    expect(healthBody.components.metrics.status).toBe('not_configured')

    const snapRes = await request.get(`${adminRoot}/observability/snapshot`, {
      headers: { Authorization: `Bearer ${rt.operatorRead}` },
    })
    expect(snapRes.status()).toBe(200)

    for (const [token, path] of [
      [rt.observer, 'worker-summary'],
      [rt.workersOnly, 'observability/snapshot'],
    ]) {
      const denied = await request.get(adminRoot + '/' + path, {
        headers: { Authorization: 'Bearer ' + token },
      })
      expect(denied.status()).toBe(403)
    }

    // UI verification: anonymous probes visible before login, then operator view renders health & snapshot.
    await page.goto('/observability')
    await expect(page.getByText('Anonymous Runtime probes')).toBeVisible({ timeout: 10000 })
    await page.getByLabel('Operator token').fill(rt.operatorRead)
    await page.getByRole('button', { name: 'Connect admin', exact: true }).click()
    await expect(page.getByRole('heading', { name: 'System health', exact: true })).toBeVisible({
      timeout: 12000,
    })
    await expect(
      page.getByRole('heading', { name: 'Deployment snapshot', exact: true }),
    ).toBeVisible({
      timeout: 12000,
    })
    const nav = page.getByRole('navigation')
    const switchOperator = async (token: string) => {
      await nav.getByText('Settings', { exact: true }).click()
      await page.getByLabel('Operator token').fill(token)
      const session = page.waitForResponse((r) => r.url().endsWith('/v1/admin/session'))
      await page.getByRole('button', { name: 'Connect admin', exact: true }).click()
      expect((await session).status()).toBe(200)
      await nav.getByText('Observability', { exact: true }).click()
    }
    await switchOperator(rt.workersOnly)
    await expect(page.getByText(/does not have observability:read/)).toBeVisible()
    await expect(page.getByRole('heading', { name: 'Deployment snapshot' })).toHaveCount(0)
    await switchOperator(rt.observer)
    await expect(page.getByRole('heading', { name: 'Deployment snapshot' })).toBeVisible()

    // Intercept the viewer locally, including the first request of the new tab.
    const id = '0123456789abcdef0123456789abcdef'
    await page
      .context()
      .route('https://trace.invalid/**', (route) => route.fulfill({ status: 200, body: 'viewer' }))
    await page.getByLabel('Trace ID', { exact: true }).fill(id)
    const viewer = page
      .context()
      .waitForEvent('request', (req) => req.url().startsWith('https://trace.invalid/'))
    await page.getByRole('link', { name: 'Open Trace' }).click()
    const external = await viewer
    expect(external.url()).toBe('https://trace.invalid/view/' + id)
    const headers = await external.allHeaders()
    expect(headers.authorization).toBeUndefined()
    expect(headers.referer).toBeUndefined()
  } finally {
    await rt.dispose()
  }
})
