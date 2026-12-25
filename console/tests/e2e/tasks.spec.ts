import { test, expect } from '@playwright/test'
import { TestRuntime } from './runtime'
const root = 'http://127.0.0.1:8080/v1/tasks'
const dev = 'http://127.0.0.1:5173'
test('Owner task lifecycle, recovery and worker takeover', async ({ page, request, context }) => {
  test.setTimeout(300000)
  const rt = new TestRuntime()
  let phase = 'setup'
  const btn = (name: string) => page.getByRole('button', { name, exact: true })
  const nav = async (title: string) => page.locator('nav').getByText(title, { exact: true }).click()
  const visible = (text: string, timeout = 12000) =>
    expect(page.getByText(text, { exact: true }).first()).toBeVisible({ timeout })
  const headers = { Authorization: 'Bearer ' + rt.token }
  const read = async (path: string) => {
    const res = await request.get(root + path, { headers })
    expect(res.status()).toBe(200)
    return res.json()
  }
  async function login(token: string) {
    await nav('Settings')
    await page.getByLabel('Owner token').fill(token)
    await btn('Test connection').click()
    await expect(page.locator('.details [role=status]')).toContainText('Connected')
  }
  async function create(delay: number, submit = true) {
    await nav('Tasks')
    await btn('Create task').click()
    await page.getByLabel('Config JSON').fill(JSON.stringify({ delay_ms: delay }))
    if (submit) await btn('Confirm creation').click()
  }
  const current = async () => {
    await visible('Task details')
    return new URL(page.url()).pathname.split('/').at(-1)!
  }
  async function cancel() {
    await btn('Cancel task').click()
    await btn('Confirm cancellation').click()
    await visible('TaskCancelled', 25000)
    await visible('Settled')
  }
  let leak = false,
    streams = 0
  const cursors: number[] = []
  const check = (text: string) => {
    if (text.includes(rt.token) || text.includes(rt.second)) leak = true
  }
  page.on('console', (m) => check(m.text()))
  page.on('pageerror', (m) => check(m.message))
  page.on('request', (r) => {
    check(r.url())
    const url = new URL(r.url())
    if (url.pathname.includes('/health/') && r.headers().authorization) leak = true
    if (url.pathname.endsWith('/events/stream')) streams++
    if (url.pathname.endsWith('/events')) cursors.push(Number(url.searchParams.get('after')))
  })
  try {
    await rt.prepare()
    phase = 'empty'
    await page.goto('/settings')
    await login(rt.token)
    await nav('Overview')
    await expect(page.getByText('Healthy', { exact: true })).toHaveCount(2)
    await visible('Sample size · 0')
    await visible('No tasks yet')
    phase = 'replay'
    let key = '',
      body = ''
    await page.route(
      dev + '/v1/tasks',
      async (route) => {
        key = route.request().headers()['idempotency-key'] ?? ''
        body = route.request().postData() ?? ''
        await route.fetch()
        await route.abort('failed')
      },
      { times: 1 },
    )
    await create(200)
    const replay = page.waitForRequest(
      (r) => r.method() === 'POST' && r.url() === dev + '/v1/tasks',
    )
    await btn('Retry original request').click()
    const retried = await replay
    expect(
      !!key && key === retried.headers()['idempotency-key'] && body === retried.postData(),
    ).toBe(true)
    const id = await current()
    expect((await read('')).tasks).toHaveLength(1)
    const conflict = await request.post(root, {
      headers: { ...headers, 'Idempotency-Key': key },
      data: { ...JSON.parse(body), input: 'edited' },
    })
    expect(conflict.status()).toBe(409)
    phase = 'pending'
    await visible('TaskCreated')
    await visible('pending')
    await cancel()
    expect((await read('/' + id)).status).toBe('cancelled')
    phase = 'ownership'
    await login(rt.second)
    await nav('Tasks')
    await visible('No tasks yet')
    await page.goto('/tasks/' + id)
    await login(rt.second)
    await page.goBack()
    await expect(page.getByRole('alert')).toContainText('not visible')
    await login(rt.token)
    phase = 'pagination'
    for (let i = 0; i < 21; i++) {
      const res = await request.post(root, {
        headers,
        data: { agent_type: 'unmatched-fixture', agent_version: '1', input: i },
      })
      expect(res.status()).toBe(201)
    }
    await nav('Overview')
    await visible('Sample size · 20')
    await expect(page.locator('tbody tr')).toHaveCount(20)
    await nav('Tasks')
    await page.getByRole('combobox', { name: 'Status', exact: true }).selectOption('pending')
    await expect(page.locator('tbody tr')).toHaveCount(20)
    await page.getByText('Filter and sort this page').click()
    await page.getByPlaceholder('Exact match').fill('absent')
    await visible('0 / 20')
    await btn('Next').click()
    await visible('0 / 1')
    await page.getByPlaceholder('Exact match').fill('')
    await page.locator('tbody a').first().click()
    await visible('Task details')
    await page.getByText('Back to Tasks').click()
    await visible('1 / 1')
    await btn('Previous').click()
    await visible('20 / 20')
    await btn('Next').click()
    await visible('1 / 1')
    await page.reload()
    await login(rt.token)
    await page.goBack()
    await visible('1 / 1')
    phase = 'stale'
    await rt.stop()
    await btn('Refresh').click()
    await expect(page.getByRole('alert')).toContainText('Stale data')
    await rt.start()
    await btn('Retry').click()
    await expect(page.getByRole('alert')).toHaveCount(0)
    phase = 'echo'
    rt.launch(0)
    await create(3500)
    const echo = await current()
    await visible('AttemptStarted', 22000)
    await visible('Live')
    const last = Number((await page.locator('.task-event code').last().innerText()).slice(1))
    const before = cursors.length
    phase = 'offline'
    const hide = async (hidden: boolean) =>
      page.evaluate((h) => {
        Object.defineProperty(document, 'hidden', { configurable: true, value: h })
        document.dispatchEvent(new Event('visibilitychange'))
      }, hidden)
    await hide(true)
    await visible('Paused')
    await context.setOffline(true)
    await hide(false)
    await visible('Reconnecting')
    await expect
      .poll(async () => (await read('/' + echo)).status, { timeout: 25000 })
      .toBe('succeeded')
    await context.setOffline(false)
    await visible('TaskSucceeded', 30000)
    await visible('Settled')
    expect(cursors.slice(before)).toContain(last)
    const attempts = (await read('/' + echo + '/attempts')).attempts
    await visible('Run ' + attempts[0].run_id)
    const result = (await read('/' + echo + '/result')).result
    await expect(page.locator('details[open] pre')).toHaveText(JSON.stringify(result))
    expect(await page.locator('.task-event').count()).toBe(
      (await read('/' + echo + '/events')).events.length,
    )
    const settled = streams
    await nav('Overview')
    await visible('Sample size · 20')
    expect(streams).toBe(settled)
    phase = 'running-cancel'
    await create(45000)
    const delayed = await current()
    await visible('AttemptStarted', 20000)
    await cancel()
    expect((await read('/' + delayed)).status).toBe('cancelled')
    phase = 'takeover'
    await create(3500)
    const takeover = await current()
    await visible('AttemptStarted', 20000)
    await rt.killWorker()
    rt.launch(1)
    await visible('TaskRetrying', 65000)
    await visible('TaskSucceeded', 35000)
    await visible('Settled')
    const history = (await read('/' + takeover + '/attempts')).attempts
    expect(history).toHaveLength(2)
    expect(history[0].worker_id !== history[1].worker_id).toBe(true)
    await visible('Attempt 2')
    phase = 'expired'
    await page.route(/\/v1\/tasks\?limit=20$/, async (route) =>
      route.continue({
        headers: { ...route.request().headers(), authorization: 'Bearer expired' },
      }),
    )
    await nav('Tasks')
    await visible('Unauthorized')
    await visible('Connect a runtime')
    expect(leak).toBe(false)
  } finally {
    test
      .info()
      .annotations.push({ type: 'phase', description: phase === 'setup' ? rt.stage : phase })
    await context.setOffline(false)
    await page.close()
    await rt.dispose()
  }
})
