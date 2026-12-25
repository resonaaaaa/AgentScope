import { it, expect } from 'vitest'
import { render, screen } from '@testing-library/react'
import { Distribution } from './index'
it('counts only returned tasks including unknown states', () => {
  const rows = ['pending', 'pending', 'new'].map((status) => ({
    task_id: 'a',
    status,
    agent_type: 'echo',
    agent_version: '1',
    attempt_count: 0,
    version: 1,
    updated_at: '',
    created_at: '',
  }))
  const { rerender } = render(<Distribution rows={rows} />)
  expect(screen.getByText('pending')).toHaveTextContent('pending2')
  expect(screen.getByText('other')).toHaveTextContent('other1')
  rerender(<Distribution rows={[]} />)
  expect(screen.getAllByText('0')).toHaveLength(6)
})
