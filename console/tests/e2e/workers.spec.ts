import { test, expect } from '@playwright/test'
import { TestRuntime } from './runtime'

const adminRoot = 'http://127.0.0.1:8080/v1/admin'
const tasksRoot = 'http://127.0.0.1:8080/v1/tasks'

test('Worker management auth isolation, overview, detail, heartbeats and drain', async ({
  page,
  request,
}) => {
  test.setTimeout(180000)
  const rt = new TestRuntime()
  try {
    await rt.prepare()

    // M5-V25: Owner token and missing token rejected with 401 on admin API.
    const unauthRes = await request.get(`${adminRoot}/worker-summary`)
    expect(unauthRes.status()).toBe(401)
    const ownerRes = await request.get(`${adminRoot}/worker-summary`, {
      headers: { Authorization: `Bearer ${rt.token}` },
    })
    expect(ownerRes.status()).toBe(401)

    // M5-V20: Empty cluster summary & list via admin API.
    const emptySummary = await request.get(`${adminRoot}/worker-summary`, {
      headers: { Authorization: `Bearer ${rt.operatorRead}` },
    })
    expect(emptySummary.status()).toBe(200)
    const emptyBody = await emptySummary.json()
    expect(emptyBody.total).toBe(0)

    // Launch real worker 0 and wait until registered.
    rt.launch(0)
    let workerID = ''
    let registrationID = ''
    await expect
      .poll(
        async () => {
          const res = await request.get(`${adminRoot}/workers`, {
            headers: { Authorization: `Bearer ${rt.operatorRead}` },
          })
          const body = await res.json()
          if (body.workers?.length > 0) {
            workerID = body.workers[0].worker_id
            registrationID = body.workers[0].registration_id
          }
          return body.workers?.length ?? 0
        },
        { timeout: 15000 },
      )
      .toBeGreaterThan(0)

    // M5-V23: Read-only operator forbidden on drain.
    const forbiddenDrain = await request.post(`${adminRoot}/workers/${workerID}/drain`, {
      headers: {
        Authorization: `Bearer ${rt.operatorRead}`,
        'Content-Type': 'application/json',
      },
      data: { expected_registration_id: registrationID },
    })
    expect(forbiddenDrain.status()).toBe(403)

    // Create a delayed task so worker 0 holds an active lease.
    const createRes = await request.post(tasksRoot, {
      headers: {
        Authorization: `Bearer ${rt.token}`,
        'Content-Type': 'application/json',
      },
      data: {
        agent_type: 'echo',
        agent_version: '1',
        schema_version: '1',
        input: { topic: 'worker-drain-e2e' },
        config: { delay_ms: 8000 },
      },
    })
    expect(createRes.status()).toBe(201)

    // Connect Workers UI directly with Operator token (without Owner session).
    await page.goto('/workers')
    await page.getByLabel('Operator token').fill(rt.operatorDrain)
    await page.getByRole('button', { name: 'Connect admin' }).click()
    await expect(page.getByText(workerID)).toBeVisible({ timeout: 12000 })

    // Open worker detail and trigger drain.
    await page.getByRole('link', { name: workerID }).click()
    await expect(page.getByText(registrationID)).toBeVisible({ timeout: 12000 })
    await page.getByRole('button', { name: 'Drain worker' }).click()
    await page.getByRole('button', { name: 'Confirm drain' }).click()

    await expect(page.getByText(/Draining/i).first()).toBeVisible({ timeout: 12000 })

    // Verify stale registration ID returns 409 conflict.
    const conflictDrain = await request.post(`${adminRoot}/workers/${workerID}/drain`, {
      headers: {
        Authorization: `Bearer ${rt.operatorDrain}`,
        'Content-Type': 'application/json',
      },
      data: { expected_registration_id: 'stale-registration' },
    })
    expect(conflictDrain.status()).toBe(409)
    const conflictBody = await conflictDrain.json()
    expect(conflictBody.error).toBe('worker_registration_changed')
  } finally {
    await rt.dispose()
  }
})
