import { test, expect } from 'vitest'
import { cn } from '@/lib/utils'
test('component overrides resolve from the shared alias', () => {
  expect(cn('px-2', false, 'px-4')).toBe('px-4')
})
