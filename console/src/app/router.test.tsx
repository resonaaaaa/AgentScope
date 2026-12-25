import { test, expect, vi } from 'vitest'
import { createMemoryRouter, RouterProvider } from 'react-router-dom'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { routes, PageError } from './router'
import { Providers } from './providers'

function mount(path: string) {
  const router = createMemoryRouter(routes, { initialEntries: [path] })
  render(
    <Providers>
      <RouterProvider router={router} />
    </Providers>,
  )
}
test('root redirects, layout keeps navigation and theme', async () => {
  const user = userEvent.setup()
  document.documentElement.classList.remove('dark')
  mount('/')
  expect(await screen.findByRole('heading', { name: 'Overview' })).toBeVisible()
  const nav = within(screen.getByRole('navigation', { name: 'Main' }))
  expect(nav.getByText('Overview')).toHaveAttribute('aria-current', 'page')
  await user.click(screen.getByRole('button', { name: /Switch to/ }))
  expect(localStorage.getItem('console.theme')).toBe('dark')
  await user.click(nav.getByText('Tasks'))
  expect(await screen.findByRole('heading', { name: 'Tasks' })).toBeVisible()
})
test('a broken page can retry in place and leaves Settings accessible', async () => {
  vi.spyOn(console, 'error').mockImplementation(() => {})
  let broken = true
  const root = routes[0]!
  const router = createMemoryRouter(
    [
      {
        ...root,
        children: [
          ...root.children,
          {
            path: 'fault',
            Component: () => {
              if (broken) throw Error('test fault')
              return <h1>Recovered</h1>
            },
            ErrorBoundary: PageError,
          },
        ],
      },
    ],
    { initialEntries: ['/fault'] },
  )
  render(
    <Providers>
      <RouterProvider router={router} />
    </Providers>,
  )
  expect(await screen.findByText('Try again')).toBeVisible()
  expect(screen.getByText('Settings')).toBeVisible()
  broken = false
  await userEvent.click(screen.getByText('Try again'))
  expect(await screen.findByText('Recovered')).toBeVisible()
  await userEvent.click(screen.getByText('Settings'))
  expect(await screen.findByRole('heading', { name: 'Settings' })).toBeVisible()
})
