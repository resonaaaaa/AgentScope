import { it, expect, vi } from 'vitest'
import { createQueryClient, resourceKey } from '../query-client'
import { ConnectionController } from './controller'
import { normalizeAddress, resolveTarget } from './address'
import { APIError } from '@/api/errors'
import type { Transport } from '@/api/client'
const A = 'http://127.0.0.1:8080'
const B = 'https://api.example'
it('only accepts service roots and never silently redirects a direct request', () => {
  for (const bad of [
    'ftp://a',
    'http://remote',
    'https://user:pw@a',
    'https://a?',
    B + '#',
    B + '/v1',
    B + '/a/..',
    B + '\\path',
    'file:///tmp',
    'http://127.example',
  ])
    expect(normalizeAddress(bad)).toBeUndefined()
  expect(normalizeAddress('http://[::1]:8080/')).toBe('http://[::1]:8080')
  expect(resolveTarget(A, location.origin, A)).toMatchObject({
    mode: 'Local proxy',
    origin: location.origin,
  })
  expect(resolveTarget(B + '/', location.origin, A)).toMatchObject({ mode: 'Direct', origin: B })
  expect(resolveTarget(B, B, null)?.mode).toBe('Same origin')
})
it('invalidates sessions and ignores a late success even if the transport ignores abort', async () => {
  const cache = createQueryClient()
  let complete!: () => void
  let signal: AbortSignal | undefined
  const probe = vi.fn((t: Transport) => {
    if (t.origin === B) return Promise.reject(new APIError(403, 'forbidden', 'denied'))
    signal = t.signal
    return new Promise<object>((resolve) => {
      complete = () => resolve({})
    })
  })
  const c = new ConnectionController(cache, A, probe)
  const old = c.test('private')
  await c.test('ignored')
  expect(probe).toHaveBeenCalledTimes(1)
  const key = resourceKey('tasks', c.snapshot().session)
  cache.setQueryData(key, 42)
  const keys = cache
    .getQueryCache()
    .getAll()
    .map((query) => query.queryKey)
  expect(JSON.stringify(keys)).not.toContain('private')
  expect(cache.getMutationCache().getAll()).toHaveLength(0)
  c.save(B)
  expect(signal?.aborted).toBe(true)
  expect(cache.getQueryData(key)).toBeUndefined()
  await c.test()
  expect(probe).toHaveBeenCalledTimes(1)
  await c.test('new-owner')
  complete()
  await old
  expect(c.snapshot()).toMatchObject({ address: B, status: 'Unauthorized', canRetry: false })
  expect(JSON.stringify(c.snapshot())).not.toContain('private')
  expect(JSON.stringify(localStorage)).not.toContain('private')
})
it('clears Owner-scoped data on rotation and disconnect, bypassing cache on every manual check', async () => {
  const q = createQueryClient()
  const probe = vi.fn().mockResolvedValue({})
  const c = new ConnectionController(q, A, probe)
  await c.test('first')
  const key = resourceKey('tasks', c.snapshot().session)
  q.setQueryData(key, 42)
  await c.test()
  expect(q.getQueryData(key)).toBe(42)
  await c.test('second')
  expect(q.getQueryData(key)).toBeUndefined()
  expect(probe).toHaveBeenCalledTimes(3)
  c.disconnect()
  await c.test()
  expect(c.snapshot().status).toBe('Disconnected')
  expect(probe).toHaveBeenCalledTimes(3)
})
it('reuses a GET for 30s and collects unobserved entries after five minutes', async () => {
  vi.useFakeTimers()
  const q = createQueryClient()
  const queryFn = vi.fn().mockResolvedValue(10)
  const queryKey = resourceKey('tasks', 5, { limit: 1 })
  const get = () => q.fetchQuery({ queryKey, queryFn })
  await get()
  await vi.advanceTimersByTimeAsync(29999)
  await get()
  expect(queryFn).toHaveBeenCalledTimes(1)
  await vi.advanceTimersByTimeAsync(2)
  await get()
  expect(queryFn).toHaveBeenCalledTimes(2)
  await vi.advanceTimersByTimeAsync(300000)
  expect(q.getQueryData(queryKey)).toBeUndefined()
})
it.each([
  [503, 'server_error', 2],
  [0, 'network', 2],
  [0, 'timeout', 2],
  [0, 'cancelled', 1],
  [200, 'invalid_response', 1],
  [401, 'unauthorized', 1],
] as const)('limits retries for %s %s', async (status, code, n) => {
  vi.useFakeTimers()
  const q = createQueryClient()
  const queryFn = vi.fn().mockRejectedValue(new APIError(status, code, 'safe'))
  const result = q.fetchQuery({ queryKey: ['retry'], queryFn }).catch(() => null)
  await vi.advanceTimersByTimeAsync(4000)
  await result
  expect(queryFn).toHaveBeenCalledTimes(n)
  expect(q.getDefaultOptions().mutations?.retry).toBe(false)
})
