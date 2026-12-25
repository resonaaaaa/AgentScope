import { expect, it, vi } from 'vitest'
import { example, freeze, replayable, definition } from './definition'
it('freezes an exact request until the 24h boundary', () => {
  vi.useFakeTimers()
  const request = freeze({ ...example, input: '9007199254740993' })
  expect(request.body).toContain('9007199254740993')
  expect(freeze(example).key).not.toBe(request.key)
  expect(replayable(request)).toBe(true)
  vi.advanceTimersByTime(86400000)
  expect(replayable(request)).toBe(false)
})
it('validates bytes, duplicate keys, policy and shape', () => {
  for (const invalid of [
    { type: '中'.repeat(43) },
    { input: 'null' },
    { config: '[]' },
    { priority: '2147483648' },
    { timeout: '0' },
    { attempts: '-1' },
    { input: '{"a":[{"b":1,"b":2}]}' },
    { deadline: '2000-01-01' },
  ])
    expect(() => definition({ ...example, ...invalid })).toThrow()
})
