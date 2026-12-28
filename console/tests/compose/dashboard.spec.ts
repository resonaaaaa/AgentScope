import { readFileSync } from 'node:fs'
import { parseEnv } from 'node:util'
import { expect, test } from '@playwright/test'

test('Nginx dashboard metrics and Task / Attempt links to Grafana', async ({ page, context }) => {
  // Read only the generated credentials of the selected local demonstration.
  const env = parseEnv(
    readFileSync(process.env.CONSOLE_COMPOSE_ENV || '../deploy/compose/.env', 'utf8'),
  )
  const base = 'http://127.0.0.1:' + Number(env.CONSOLE_PORT)
  const grafana = 'http://127.0.0.1:' + Number(env.GRAFANA_PORT)
  const headers = { Authorization: 'Bearer ' + env.OWNER_TOKEN_A }
  const created = await page.request.post(base + '/v1/tasks', {
    headers,
    data: {
      agent_type: 'echo',
      agent_version: '1',
      schema_version: '1',
      input: { topic: 'verify' },
      config: { delay_ms: 200 },
    },
  })
  expect(created.status()).toBe(201)
  const id = (await created.json()).task_id
  const execution = async () =>
    (await page.request.get(base + '/v1/tasks/' + id + '/execution', { headers })).json()
  await expect
    .poll(async () => (await execution()).task.status, { timeout: 30000 })
    .toBe('succeeded')
  const summary = await execution()
  await page.goto(base + '/settings')
  await page.getByLabel('Owner token').fill(env.OWNER_TOKEN_A!)
  await page.getByRole('button', { name: 'Test connection', exact: true }).click()
  await expect(page.locator('.details [role=status]')).toContainText('Connected')
  await page.getByLabel('Operator token').fill(env.OPERATOR_OBS_TOKEN!)
  const auth = page.waitForResponse((r) => r.url().endsWith('/v1/admin/session'))
  await page.getByRole('button', { name: 'Connect admin', exact: true }).click()
  expect((await auth).status()).toBe(200)
  const nav = page.getByRole('navigation')
  const response = page.waitForResponse((r) => r.url().includes('/observability/metrics?'))
  await nav.getByText('Observability', { exact: true }).click()
  const metrics = await (await response).json()
  const series = metrics.series.find((s: { name: string }) => s.name === 'tasks.throughput')
  expect(series.status).toBe('ok')
  const latest = series.points.at(-1)
  expect(latest.value).toEqual(expect.any(Number))
  const value = Number.isInteger(latest.value) ? String(latest.value) : latest.value.toFixed(2)
  const card = page.locator('.obs-chart-card').filter({ hasText: 'tasks.throughput' })
  await expect(card.locator('.obs-chart-value')).toHaveText(value + ' tasks/s')

  // Authenticate Grafana independently. Browser cookies stay in this test context.
  const login = await page.request.post(grafana + '/login', {
    data: { user: env.GRAFANA_ADMIN_USER, password: env.GRAFANA_ADMIN_PASSWORD },
  })
  expect(login.ok()).toBe(true)
  const dash = await page.request.get(grafana + '/api/dashboards/uid/agentscope-overview')
  const expr = (await dash.json()).dashboard.panels[0].targets[0].expr
  expect(expr).toBe('agentscope:tasks_terminal_throughput:rate1m')
  const prom = grafana + '/api/datasources/proxy/uid/agentscope-prometheus/api/v1/query'
  const query = async (query: string, time: string) => {
    const result = await page.request.get(prom, { params: { query, time } })
    const samples = (await result.json()).data.result
    expect(samples).toHaveLength(1)
    return Number(samples[0].value[1])
  }
  // Recompute from each underlying counter at the actual evaluation time.
  // The panel rule runs every 5s, while the API grid ends on whole seconds.
  const rawRate = async (time: string) => {
    const rates = await Promise.all(
      ['completed', 'failed', 'cancelled'].map((kind) =>
        query('sum(rate(agentscope_tasks_' + kind + '_total[1m]))', time),
      ),
    )
    return rates.reduce((a, b) => a + b, 0)
  }
  expect(latest.value).toBeCloseTo(await rawRate(latest.timestamp), 7)
  const ruleTime = await query('timestamp(' + expr + ')', latest.timestamp)
  const lag = Date.parse(latest.timestamp) / 1000 - ruleTime
  expect(lag).toBeGreaterThanOrEqual(0)
  expect(lag).toBeLessThanOrEqual(10)
  const ruleValue = await query(expr, latest.timestamp)
  expect(ruleValue).toBeCloseTo(await rawRate(String(ruleTime)), 7)
  test.info().annotations.push({
    type: 'phase',
    description:
      'API ' +
      latest.timestamp +
      ' ' +
      latest.value +
      ' tasks/s, rule ' +
      ruleValue +
      ' tasks/s, lag ' +
      lag +
      's',
  })

  await nav.getByText('Executions', { exact: true }).click()
  await page.getByRole('link', { name: id, exact: true }).click()
  for (const [label, trace] of [
    ['Task Trace', summary.task.trace_id],
    ['Attempt Trace', summary.attempts[0].trace_id],
  ] as const) {
    const link = page.locator('span[aria-label="' + label + '"]').getByRole('link')
    const url = new URL((await link.getAttribute('href'))!)
    expect(url.origin).toBe(grafana)
    expect(decodeURIComponent(url.href)).toContain(trace)
    const opened = context.waitForEvent('page')
    const first = context.waitForEvent('request', (req) =>
      req.url().startsWith(grafana + '/explore'),
    )
    await link.click()
    const viewer = await opened
    const sent = await (await first).allHeaders()
    expect(sent.authorization).toBeUndefined()
    expect(sent.referer).toBeUndefined()
    await expect(viewer).toHaveURL(/\/explore/)
    await expect
      .poll(async () => {
        const spans = await page.request.get(
          grafana + '/api/datasources/proxy/uid/agentscope-tempo/api/traces/' + trace,
        )
        return spans.ok()
      })
      .toBe(true)
    await viewer.close()
  }
})
