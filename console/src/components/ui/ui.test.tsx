import { test, expect, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import {
  Dialog,
  Button,
  DialogContent,
  Toaster,
  toast,
  DropdownMenu,
  Tabs,
  Select,
} from '@/components/ui'
import { LoadingState, ErrorState } from '@/components/feedback'
import { StatusBadge } from '@/components/common'

test('keyboard dialog, focus restoration, toast and feedback', async () => {
  const user = userEvent.setup()
  const retry = vi.fn()
  render(
    <>
      <Dialog.Root>
        <Dialog.Trigger asChild>
          <Button>Open</Button>
        </Dialog.Trigger>
        <DialogContent>
          <Dialog.Title>Connection</Dialog.Title>
          <Dialog.Description>Verify the target</Dialog.Description>
        </DialogContent>
      </Dialog.Root>
      <Toaster theme="dark" />
      <Button onClick={() => toast.success('Saved')}>Save</Button>
      <LoadingState />
      <ErrorState retry={retry} />
      <StatusBadge status="Other" />
    </>,
  )
  await user.tab()
  await user.keyboard('{Enter}')
  expect(screen.getByRole('dialog')).toBeVisible()
  await user.keyboard('{Escape}')
  await waitFor(() => expect(screen.getByText('Open')).toHaveFocus())
  await user.click(screen.getByText('Save'))
  expect(await screen.findByText('Saved')).toBeVisible()
  expect(screen.getByRole('status')).toHaveTextContent('Loading page')
  await user.click(screen.getByText('Try again'))
  expect(retry).toHaveBeenCalledOnce()
  expect(screen.getByText('Other')).toHaveAttribute('data-tone', 'neutral')
})
test('selection, menu, tabs and busy button are keyboard accessible', async () => {
  const user = userEvent.setup()
  render(
    <>
      <Button busy>Submit</Button>
      <Select aria-label="Mode">
        <option>Local</option>
      </Select>
      <DropdownMenu.Root>
        <DropdownMenu.Trigger>Menu</DropdownMenu.Trigger>
        <DropdownMenu.Content>
          <DropdownMenu.Item>Action</DropdownMenu.Item>
        </DropdownMenu.Content>
      </DropdownMenu.Root>
      <Tabs.Root defaultValue="a">
        <Tabs.List>
          <Tabs.Trigger value="a">First</Tabs.Trigger>
          <Tabs.Trigger value="b">Second</Tabs.Trigger>
        </Tabs.List>
      </Tabs.Root>
    </>,
  )
  expect(screen.getByText('Submit')).toBeDisabled()
  await user.tab()
  expect(screen.getByRole('combobox')).toHaveFocus()
  await user.tab()
  await user.keyboard('{Enter}')
  expect(await screen.findByRole('menuitem')).toBeVisible()
  await user.keyboard('{Escape}')
  await user.click(screen.getByText('First'))
  await user.keyboard('{ArrowRight}')
  await waitFor(() => expect(screen.getByText('Second')).toHaveAttribute('aria-selected', 'true'))
})
