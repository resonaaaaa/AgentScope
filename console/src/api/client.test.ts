import { expect, it, vi } from 'vitest'
import { probeOwner } from './runtime'

const token = 'marker-T754-test'
const config = () => ({
  origin: 'http://127.0.0.1:5173',
  token,
  signal: new AbortController().signal,
})
function reply(body: unknown, status = 200, headers: Record<string, string> = {}) {
  const fetch = vi.fn().mockResolvedValue(Response.json(body, { status, headers }))
  vi.stubGlobal('fetch', fetch)
  return fetch
}
it.each([{ tasks: [] }, { tasks: [{ task_id: 'private', status: 'queued', other: 1 }] }])(
  'validates a page without retaining task data %j',
  async ({ tasks }) => {
    const fetch = reply({ tasks, next_cursor: 'opaque', request_id: 'other' }, 200, {
      'X-Request-ID': 'first',
    })
    expect(await probeOwner(config())).toEqual({ requestID: 'first' })
    expect(fetch).toHaveBeenCalledExactlyOnceWith('http://127.0.0.1:5173/v1/tasks?limit=1', {
      headers: { Authorization: 'Bearer ' + token, Accept: 'application/json' },
      method: 'GET',
      cache: 'no-store',
      credentials: 'omit',
      referrerPolicy: 'no-referrer',
      redirect: 'error',
      signal: expect.anything(),
    })
  },
)
it.each([
  {},
  { tasks: null },
  { tasks: [{}] },
  { tasks: [{ task_id: 1, status: 'ok' }] },
  { tasks: [], next_cursor: 2 },
])('rejects malformed DTO %j', async (body) => {
  reply(body)
  await expect(probeOwner(config())).rejects.toMatchObject({
    code: 'invalid_response',
    status: 200,
  })
})
it.each([
  [400, 'invalid_task_input'],
  [401, 'unauthorized'],
  [403, 'forbidden'],
  [404, 'not_found'],
  [409, 'task_state_conflict'],
  [500, 'server_error'],
  [503, 'server_error'],
] as const)('classifies %i without leaking body', async (status, code) => {
  reply({ error: token, request_id: 'from-body' }, status)
  const error = await probeOwner(config()).catch((e) => e)
  expect(error).toMatchObject({ status, code, requestID: 'from-body' })
  expect(JSON.stringify(error)).not.toContain(token)
})
it('drops HTML, invalid JSON, raw network messages, sensitive request IDs and redirects', async () => {
  for (const r of [
    new Response('<html>'),
    new Response('bad', { headers: { 'Content-Type': 'application/json' } }),
  ]) {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(r))
    await expect(probeOwner(config())).rejects.toMatchObject({ code: 'invalid_response' })
  }
  reply({ error: 'task_not_found', request_id: token }, 404)
  await expect(probeOwner(config())).rejects.toMatchObject({
    code: 'task_not_found',
    requestID: undefined,
  })
  const fetch = vi.fn().mockRejectedValue(Error(token))
  vi.stubGlobal('fetch', fetch)
  const err = await probeOwner(config()).catch((e) => e)
  expect(err).toMatchObject({ status: 0, code: 'network' })
  expect(err.message).not.toContain(token)
  expect(fetch.mock.calls[0]?.[1].redirect).toBe('error')
})
it('separates abort from a 10s deadline and clears timers', async () => {
  vi.useFakeTimers()
  vi.stubGlobal(
    'fetch',
    (_: string, { signal }: RequestInit) =>
      new Promise((_resolve, reject) => signal!.addEventListener('abort', () => reject(Error()))),
  )
  const pending = expect(probeOwner(config())).rejects.toMatchObject({ status: 0, code: 'timeout' })
  await vi.advanceTimersByTimeAsync(10000)
  await pending
  const a = new AbortController()
  const aborted = expect(probeOwner({ ...config(), signal: a.signal })).rejects.toMatchObject({
    code: 'cancelled',
  })
  a.abort()
  await aborted
  expect(vi.getTimerCount()).toBe(0)
})
