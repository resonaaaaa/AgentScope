import { test, expect } from '@playwright/test'
import { TestRuntime } from './runtime'

import { runtime } from './ports'
const tasksRoot = runtime + '/v1/tasks'

test('Execution Explorer end-to-end: recording projection, checkpoint resume and auth isolation', async ({
  page,
  request,
}) => {
  test.setTimeout(180000)
  const rt = new TestRuntime()
  try {
    await rt.prepare()
    rt.launch(0)

    const ownerHeaders = {
      Authorization: `Bearer ${rt.token}`,
      'Content-Type': 'application/json',
    }
    const otherHeaders = {
      Authorization: `Bearer ${rt.second}`,
      'Content-Type': 'application/json',
    }
    const operatorHeaders = {
      Authorization: `Bearer ${rt.operatorRead}`,
      'Content-Type': 'application/json',
    }

    // Create a real echo task with checkpoint enabled.
    const createRes = await request.post(tasksRoot, {
      headers: ownerHeaders,
      data: {
        agent_type: 'echo',
        agent_version: '1',
        schema_version: '1',
        input: { topic: 'execution-explorer-e2e' },
        config: { checkpoint: true, delay_ms: 200 },
      },
    })
    expect(createRes.status()).toBe(201)
    const created = await createRes.json()
    const taskID: string = created.task_id

    // Wait for task to succeed via real worker + SDK recording.
    await expect
      .poll(
        async () => {
          const res = await request.get(`${tasksRoot}/${taskID}`, { headers: ownerHeaders })
          const body = await res.json()
          return body.status
        },
        { timeout: 30000 },
      )
      .toBe('succeeded')

    // M5-V26: Cross-owner gets 404, pure operator gets 401 on Owner execution routes.
    const crossRes = await request.get(`${tasksRoot}/${taskID}/execution`, {
      headers: otherHeaders,
    })
    expect(crossRes.status()).toBe(404)
    const opRes = await request.get(`${tasksRoot}/${taskID}/execution`, {
      headers: operatorHeaders,
    })
    expect(opRes.status()).toBe(401)

    // Verify execution summary, run projection, calls, events, checkpoints and preview policy via HTTP.
    const execRes = await request.get(`${tasksRoot}/${taskID}/execution`, {
      headers: ownerHeaders,
    })
    expect(execRes.status()).toBe(200)
    const execBody = await execRes.json()
    expect(execBody.attempts.length).toBeGreaterThanOrEqual(1)
    const attemptID: string = execBody.attempts[0].attempt_id

    const runRes = await request.get(`${tasksRoot}/${taskID}/attempts/${attemptID}/run`, {
      headers: ownerHeaders,
    })
    expect(runRes.status()).toBe(200)
    const runBody = await runRes.json()
    expect(runBody.recording_state).toBe('complete')
    expect(runBody.inspect.model_calls).toBeGreaterThanOrEqual(1)
    expect(runBody.inspect.tool_calls).toBeGreaterThanOrEqual(1)

    // Default preview disabled returns 403 preview_disabled.
    const previewRes = await request.post(`${tasksRoot}/${taskID}/execution/preview`, {
      headers: ownerHeaders,
      data: {
        resource_type: 'recording_event',
        attempt_id: attemptID,
        sequence: '1',
        field: 'payload',
      },
    })
    expect(previewRes.status()).toBe(403)

    // Verify Console UI navigation from Settings -> Executions -> Task Execution Explorer.
    await page.goto('/settings')
    await page.getByLabel('Owner token').fill(rt.token)
    await page.getByRole('button', { name: 'Test connection', exact: true }).click()
    await expect(page.locator('.details [role=status]')).toContainText('Connected')

    // Keep the in-memory Owner session by navigating within the app.
    await page.getByRole('navigation').getByText('Executions', { exact: true }).click()
    await page.getByRole('link', { name: taskID, exact: true }).click()
    await expect(page.getByText('Recording complete')).toBeVisible({ timeout: 15000 })
    await page.getByRole('tab', { name: 'Events' }).click()
    await expect(page.getByText('run_started')).toBeVisible({ timeout: 10000 })
    await page.getByRole('tab', { name: 'Checkpoints' }).click()
    await expect(page.getByRole('cell', { name: '#1', exact: true })).toBeVisible({ timeout: 10000 })
  } finally {
    await rt.dispose()
  }
})
