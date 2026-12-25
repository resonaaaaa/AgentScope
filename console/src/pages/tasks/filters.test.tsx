import { it, expect } from 'vitest'
import { render, screen } from '@testing-library/react'
import { filters, matches, newest } from './filters'
import { Payload } from './detail'
it('keeps cursor opaque and filters [from,to) without mutating server order', () => {
  const q = new URLSearchParams({
    cursor: 'a+=',
    agent: 'a',
    from: '2025-01-01',
    to: '2025-01-02',
    sort: 'oldest',
  })
  expect(filters(q)).toEqual({ cursor: 'a+=', status: '', limit: 20 })
  const rows = ['02', '01'].map((day) => ({
    task_id: day,
    created_at: '2025-01-' + day,
    agent_type: 'a',
    agent_version: '1',
    updated_at: '',
    status: 'x',
    attempt_count: 1,
    version: 2,
  }))
  expect(matches(rows, q)).toEqual([rows[1]])
  expect(rows[0]?.task_id).toBe('02')
  expect(newest({ version: 2 }, { version: 1 }).version).toBe(2)
})
it('collapses, masks secrets and keeps JSON falsey values and large numbers', () => {
  render(
    <Payload
      title="Input"
      text='{"secret":"hidden","data":[false,null,0,"",123456789123456789]}'
    />,
  )
  expect(screen.getByText('Input').closest('details')).not.toHaveAttribute('open')
  expect(document.body.textContent).not.toContain('hidden')
  expect(document.body.textContent).toContain('[false,null,0,"",123456789123456789]')
})
