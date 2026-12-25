import { it, expect, vi } from 'vitest'
import { ownerAPI, attempt, event, page } from './tasks'
import { ConnectionController } from '@/app/connection/controller'
import { createQueryClient } from '@/app/query-client'
import { health } from './health'
const origin = 'http://localhost:8080',
  signal = new AbortController().signal
const api = ownerAPI({ origin, signal, token: 'test' }, vi.fn())
const date = '2026-01-01T00:00:00Z'
const item = {
  task_id: 'T',
  agent_type: 'echo',
  agent_version: '1',
  attempt_count: 0,
  version: 1,
  status: 'future',
  created_at: date,
  updated_at: date,
}
it('accepts unknown statuses, empty pages and unbound attempts, rejects unsafe counters', () => {
  expect(page.parse({ tasks: [item] }).tasks[0]?.status).toBe('future')
  expect(page.safeParse({ tasks: [] }).success).toBe(true)
  expect(page.safeParse({ tasks: [{ ...item, version: 2 ** 53 }] }).success).toBe(false)
  expect(
    attempt.parse({ ...item, attempt_id: 'a', attempt_number: 1, fencing_token: 42 }),
  ).not.toHaveProperty('fencing_token')
  expect(
    event.safeParse({
      task_id: 'T',
      event_id: 'e',
      event_type: 'x',
      sequence: 0,
      created_at: date,
      payload: null,
    }).success,
  ).toBe(false)
})
it('encodes cursors, keeps numeric literals and distinguishes conflicts', async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(Response.json({ tasks: [] }))
    .mockResolvedValueOnce(
      new Response(
        '{"task_id":"T","attempt_id":"a","created_at":"' + date + '","result":9007199254740993}',
        { headers: { 'content-type': 'application/json' } },
      ),
    )
    .mockResolvedValueOnce(Response.json({ error: 'idempotency_conflict' }, { status: 409 }))
  vi.stubGlobal('fetch', fetch)
  await api.listTasks({ status: 'running', cursor: 'x+/=', limit: 20 })
  expect(fetch.mock.calls[0]?.[0]).toContain('limit=20&status=running&cursor=x%2B%2F%3D')
  expect((await api.result('T')).result).toBe('9007199254740993')
  await expect(api.createTask('{}', 'abc')).rejects.toMatchObject({ code: 'idempotency_conflict' })
  await expect(api.getTask('..')).rejects.toMatchObject({ code: 'invalid_response' })
})
it('rotates the whole session, 403 remains local and 401 resets access', async () => {
  const c = new ConnectionController(createQueryClient(), origin, async () => ({}))
  await c.test('A')
  const old = c.operations(c.snapshot().session)!
  let done!: () => void
  vi.stubGlobal(
    'fetch',
    vi.fn().mockImplementation(
      () =>
        new Promise((resolve) => {
          done = () => resolve(Response.json({ tasks: [] }))
        }),
    ),
  )
  const late = old.listTasks({ limit: 20, status: '', cursor: '' })
  await c.test('B')
  done()
  await expect(late).rejects.toMatchObject({ code: 'cancelled' })
  expect(old.signal.aborted).toBe(true)
  const current = c.operations(c.snapshot().session)!
  for (const status of [403, 401]) {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(Response.json({}, { status })))
    await expect(current.getTask('T')).rejects.toMatchObject({ status })
    expect(c.snapshot().status).toBe(status === 403 ? 'Connected' : 'Unauthorized')
  }
})
it('keeps probes anonymous, rejects fallback HTML and reports 503', async () => {
  const f = vi
    .fn()
    .mockResolvedValueOnce(new Response('<html>'))
    .mockResolvedValueOnce(new Response(null, { status: 503 }))
  vi.stubGlobal('fetch', f)
  await expect(health(origin, 'live', signal)).rejects.toMatchObject({ code: 'probe_failed' })
  expect(f.mock.calls[0]?.[1]).not.toHaveProperty('headers')
  await expect(health(origin, 'ready', signal)).rejects.toMatchObject({ status: 503 })
})

it('discards a delayed create and never consumes a stale stream after rotation', async () => {
  const c = new ConnectionController(createQueryClient(), origin, async () => ({}))
  await c.test('one')
  const old = c.operations(c.snapshot().session)!
  let finish!: () => void
  vi.stubGlobal(
    'fetch',
    vi.fn().mockImplementation(
      () =>
        new Promise((resolve) => {
          finish = () => resolve(Response.json(item, { status: 201 }))
        }),
    ),
  )
  const create = old.createTask('{}', 'original')
  await c.test('two')
  finish()
  await expect(create).rejects.toMatchObject({ code: 'cancelled' })
  const consume = vi.fn()
  await expect(old.stream('T', 4, true, signal, consume)).rejects.toMatchObject({
    code: 'cancelled',
  })
  expect(consume).not.toHaveBeenCalled()
})
it('uses the exclusive SSE header on reconnect and applies separate handshake and idle deadlines', async () => {
  vi.useFakeTimers()
  const fetch = vi.fn(
    async (_url: string, init: RequestInit) =>
      new Response(
        new ReadableStream({
          start(controller) {
            init.signal?.addEventListener('abort', () => controller.error(Error('closed')))
          },
        }),
        { headers: { 'content-type': 'text/event-stream' } },
      ),
  )
  vi.stubGlobal('fetch', fetch)
  const pending = api
    .stream('T', 12, true, signal, async (reader) => {
      await reader.read()
    })
    .catch((e) => e)
  await vi.advanceTimersByTimeAsync(11000)
  expect(fetch.mock.calls[0]?.[1].headers).toMatchObject({
    'Last-Event-ID': '12',
    Accept: 'text/event-stream',
  })
  expect(fetch.mock.calls[0]?.[1].signal?.aborted).toBe(false)
  await vi.advanceTimersByTimeAsync(34001)
  expect(await pending).toMatchObject({ code: 'timeout' })
})
