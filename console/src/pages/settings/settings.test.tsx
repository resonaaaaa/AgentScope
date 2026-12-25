import { it, expect, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Providers } from '@/app/providers'
import { Component } from './index'
it('persists the confirmed endpoint only, clears credentials and routes to the selected target', async () => {
  localStorage.clear()
  const user = userEvent.setup()
  const pending = vi.fn().mockImplementation(() => Promise.resolve(Response.json({ tasks: [] })))
  vi.stubGlobal('fetch', pending)
  render(
    <Providers>
      <Component />
    </Providers>,
  )
  const token = () => screen.getByLabelText('Owner token')
  const test = () => screen.getByRole('button', { name: 'Test connection' })
  await user.click(test())
  expect(pending).not.toHaveBeenCalled()
  await user.type(token(), 'fake-private')
  await user.click(test())
  await screen.findByText('Connected')
  expect(token()).toHaveValue('')
  const url = screen.getByLabelText('Service URL')
  await user.clear(url)
  await user.type(url, 'https://runtime.example/')
  await user.click(screen.getByText('Save address'))
  expect(screen.getByRole('dialog')).toBeVisible()
  await user.click(screen.getByText('Confirm address'))
  await waitFor(() => expect(screen.getByText('Disconnected')).toBeVisible())
  await waitFor(() => expect(url).toHaveFocus())
  expect(localStorage.getItem('console.address')).toBe('https://runtime.example')
  await user.click(test())
  expect(pending).toHaveBeenCalledTimes(1)
  await user.type(token(), 'second-owner')
  await user.click(test())
  await screen.findByText('Connected')
  expect(pending.mock.calls[1]?.[0]).toBe('https://runtime.example/v1/tasks?limit=1')
  expect(pending.mock.calls[1]?.[1].headers.Authorization).toBe('Bearer second-owner')
  expect(JSON.stringify(localStorage)).not.toMatch(/fake-private|second-owner/)
  await user.click(screen.getByText('Disconnect'))
  expect(token()).toHaveValue('')
})
