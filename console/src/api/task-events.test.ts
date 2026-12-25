import { expect, it, vi } from 'vitest'
import { Frames, Timeline, subscribe, retryDelay } from './task-events'
import type { OwnerAPI } from './tasks'
const item = (sequence: number, event_type = 'TaskRetrying') => ({
  sequence,
  event_id: String(sequence),
  task_id: 'a',
  event_type,
  payload: { topic: '中文' },
  created_at: '2026-01-01T00:00:00Z',
})
const bytes = (s: string) => new TextEncoder().encode(s)
const frame = (n: number) =>
  'id: ' +
  n +
  '\r\nevent: TaskRetrying\r\ndata: ' +
  JSON.stringify(item(n)).replace(',"payload"', ',\r\ndata: "payload"') +
  '\r\n\r\n'
it('parses byte splits, heartbeats and multiple frames without flushing partial data', () => {
  const parser = new Frames()
  const events = Array.from(bytes(': ping\n\n' + frame(12) + frame(13).slice(0, -2))).flatMap(
    (b) => [...parser.push(Uint8Array.of(b))],
  )
  expect(events).toEqual([item(12)])
  expect([...new Frames().push(bytes(frame(13) + frame(14)))]).toHaveLength(2)
  expect(() => [...new Frames().push(bytes(frame(1).replace('id: 1', 'id: 2')))]).toThrow()
})
it('never advances past a gap, wrong task, conflict or failed registration', () => {
  const t = new Timeline('a'),
    fn = vi.fn()
  for (let i = 1; i <= 12; i++) t.apply(item(i), fn)
  expect(() => t.apply(item(14), fn)).toThrow()
  expect(() => t.apply({ ...item(13), task_id: 'b' }, fn)).toThrow()
  expect(() =>
    t.apply(item(13), () => {
      throw Error()
    }),
  ).toThrow()
  expect(t.cursor).toBe(12)
  for (const i of [13, 14, 14]) t.apply(item(i), fn)
  expect(fn).toHaveBeenCalledTimes(14)
  expect(t.settled).toBe(false)
  expect(() => t.apply({ ...item(14), event_id: 'other' }, fn)).toThrow()
  expect(() => t.apply({ ...item(15), event_id: '14' }, fn)).toThrow()
  for (let i = 15; i <= 501; i++) t.apply(item(i), fn)
  expect(t.items.length).toBe(500)
  expect(t.cursor).toBe(501)
})
it('repairs a gap via history before reopening with the committed cursor', async () => {
  const events = vi
    .fn()
    .mockResolvedValueOnce([item(1)])
    .mockResolvedValueOnce([item(2), item(3)])
    .mockResolvedValue([])
  const stream = vi.fn(async (_id, n, _reconnect, _s, read) => {
    if (n === 1) await read({ read: async () => ({ value: bytes(frame(3)) }) }, vi.fn())
    else
      await read(
        {
          read: async () => ({
            value: bytes(frame(3) + frame(4).replaceAll('TaskRetrying', 'TaskSucceeded')),
          }),
        },
        vi.fn(),
      )
  })
  const status = vi.fn(),
    items = vi.fn()
  const sub = subscribe(
    { events, stream, signal: new AbortController().signal } as unknown as OwnerAPI,
    'a',
    { status, items, refresh: async () => true },
  )
  await vi.waitFor(() => expect(status).toHaveBeenCalledWith('Settled', undefined))
  expect(events.mock.calls[1]?.[1]).toBe(1)
  expect(stream.mock.calls[1]?.slice(1, 3)).toEqual([3, true])
  expect(items).toHaveBeenCalledTimes(4)
  sub.close()
})
it('backs off five times, polls, then releases timers on cleanup', async () => {
  vi.useFakeTimers()
  const events = vi.fn().mockResolvedValue([])
  const stream = vi
    .fn()
    .mockRejectedValue(new (await import('./errors')).APIError(503, 'server_error', 'down'))
  const sub = subscribe(
    { signal: new AbortController().signal, stream, events } as unknown as OwnerAPI,
    'a',
    { status: vi.fn(), items: vi.fn(), refresh: async () => false },
  )
  expect(retryDelay(5)).toBeGreaterThanOrEqual(16000)
  await vi.advanceTimersByTimeAsync(34000)
  expect(stream).toHaveBeenCalledTimes(5)
  const before = events.mock.calls.length
  await vi.advanceTimersByTimeAsync(15000)
  expect(events.mock.calls.length).toBeGreaterThan(before)
  sub.close()
  expect(vi.getTimerCount()).toBe(0)
})

it('releases subscriptions on hide, strict remount, session rotation and close', async () => {
  const c = new AbortController()
  let count = 0,
    peak = 0
  const api = {
    signal: c.signal,
    events: vi.fn().mockResolvedValue([]),
    stream: vi.fn(
      (_id, _after, _resume, s: AbortSignal) =>
        new Promise<void>((resolve) => {
          count++
          peak = Math.max(count, peak)
          s.addEventListener('abort', () => {
            count--
            resolve()
          })
        }),
    ),
  } as unknown as OwnerAPI
  const mount = () =>
    subscribe(api, 'a', { status: vi.fn(), items: vi.fn(), refresh: async () => false })
  const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
  mount().close()
  const sub = mount()
  await vi.waitFor(() => expect(count).toBe(1))
  for (const value of [true, false, true, false]) {
    hidden.mockReturnValue(value)
    document.dispatchEvent(new Event('visibilitychange'))
    await vi.waitFor(() => expect(count).toBe(value ? 0 : 1))
  }
  c.abort()
  expect(count).toBe(0)
  expect(peak).toBe(1)
  sub.close()
})
