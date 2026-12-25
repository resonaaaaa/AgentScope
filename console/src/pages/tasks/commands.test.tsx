import { expect, it, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router-dom'
import { QueryClientProvider } from '@tanstack/react-query'
import { createQueryClient, resourceKey } from '@/app/query-client'
import type { OwnerAPI, Task } from '@/api/tasks'
import { Cancel, Create } from './commands'

it('keeps a winning success response and restores focus after dismissing confirmation', async () => {
  const cache = createQueryClient(),
    key = resourceKey('task', 1, { taskID: 'a' })
  const task = { task_id: 'a', version: 1, status: 'running' } as Task
  cache.setQueryData(key, task)
  const reload = vi.fn()
  const api = {
    signal: new AbortController().signal,
    cancelTask: vi.fn().mockResolvedValue({ ...task, version: 2, status: 'succeeded' }),
  } as unknown as OwnerAPI
  render(
    <QueryClientProvider client={cache}>
      <Cancel task={task} session={1} api={api} reload={reload} />
    </QueryClientProvider>,
  )
  const user = userEvent.setup()
  const trigger = screen.getByText('Cancel task')
  await user.click(trigger)
  await user.keyboard('{Escape}')
  await waitFor(() => expect(trigger).toHaveFocus())
  expect(api.cancelTask).not.toHaveBeenCalled()
  await user.click(trigger)
  await user.click(screen.getByText('Confirm cancellation'))
  expect(cache.getQueryData<Task>(key)?.status).toBe('succeeded')
  expect(reload).toHaveBeenCalledOnce()
})
it('never submits an invalid draft and shows an actionable validation error', async () => {
  const api = { createTask: vi.fn() } as unknown as OwnerAPI
  render(
    <MemoryRouter>
      <QueryClientProvider client={createQueryClient()}>
        <Create session={1} api={api} back={{}} />
      </QueryClientProvider>
    </MemoryRouter>,
  )
  const user = userEvent.setup()
  await user.click(screen.getByText('Create task'))
  await user.clear(screen.getByLabelText('Input JSON'))
  await user.click(screen.getByText('Confirm creation'))
  expect(screen.getByRole('alert')).toHaveTextContent('valid JSON')
  expect(api.createTask).not.toHaveBeenCalled()
})
