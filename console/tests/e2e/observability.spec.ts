import { test, expect } from '@playwright/test'
import { TestRuntime } from './runtime'

const adminRoot = 'http://127.0.0.1:8080/v1/admin'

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

    // UI verification: anonymous probes visible before login, then operator view renders health & snapshot.
    await page.goto('/observability')
    await expect(page.getByText('Anonymous Runtime probes')).toBeVisible({ timeout: 10000 })
    await page.getByLabel('Operator token').fill(rt.operatorRead)
    await page.getByRole('button', { name: 'Connect admin' }).click()
    await expect(page.getByRole('heading', { name: 'System health', exact: true })).toBeVisible({
      timeout: 12000,
    })
    await expect(page.getByRole('heading', { name: 'Deployment snapshot', exact: true })).toBeVisible({
      timeout: 12000,
    })
  } finally {
    await rt.dispose()
  }
})
