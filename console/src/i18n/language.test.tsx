import { it, expect, vi, afterEach } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Providers } from '@/app/providers'
import { Component as Settings } from '@/pages/settings'
import { Stamp } from '@/pages/tasks/shared'
import { StatusBadge } from '@/components/common'
import { formatTime } from '@/lib/format'

afterEach(() => {
  localStorage.clear()
  document.documentElement.lang = 'en'
  document.title = ''
})
function setup() {
  const at = '2026-01-30T06:25:15Z'
  return render(
    <Providers>
      <Settings />
      <Stamp at={at} />
      <StatusBadge status="future_state" />
    </Providers>,
  )
}
it('switches an active session in place and restores the preference without the token', async () => {
  const user = userEvent.setup()
  const fetch = vi.fn().mockResolvedValue(Response.json({ tasks: [] }))
  vi.stubGlobal('fetch', fetch)
  const ui = setup()
  await user.type(screen.getByLabelText('Owner token'), 'owner-marker')
  await user.click(screen.getByText('Test connection'))
  await screen.findByText('Connected')
  await user.selectOptions(screen.getByRole('combobox', { name: 'Language' }), 'zh-CN')
  expect(document.documentElement.lang).toBe('zh-CN')
  expect(document.title).toBe('AgentScope 控制台')
  expect(screen.getByText('已连接')).toBeVisible()
  expect(screen.getByText('future_state')).toBeVisible()
  expect(screen.getByText(formatTime(new Date('2026-01-30T06:25:15Z'), 'zh-CN'))).toBeVisible()
  expect(fetch).toHaveBeenCalledOnce()
  expect(localStorage.getItem('console.language')).toBe('zh-CN')
  expect(JSON.stringify(localStorage)).not.toContain('owner-marker')
  ui.unmount()
  setup()
  expect(screen.getByText('未连接')).toBeVisible()
  expect(screen.getByLabelText('所有者令牌')).toHaveValue('')
  await user.selectOptions(screen.getByLabelText('界面语言'), 'en')
  expect(document.documentElement.lang).toBe('en')
  expect(screen.getByText('Test connection')).toBeVisible()
})
it('falls back to browser Chinese, localizes validation and respects an explicit English choice', async () => {
  vi.spyOn(navigator, 'language', 'get').mockReturnValue('zh-CN')
  localStorage.setItem('console.language', 'bad-value')
  const user = userEvent.setup()
  const ui = setup()
  await user.click(screen.getByText('测试连接'))
  expect(screen.getByRole('alert')).toHaveTextContent('请输入所有者令牌')
  const url = screen.getByLabelText('服务地址')
  await user.clear(url)
  await user.type(url, 'https://example.test')
  await user.click(screen.getByText('保存地址'))
  expect(within(screen.getByRole('dialog')).getByText('确认地址')).toBeVisible()
  await user.keyboard('{Escape}')
  await user.selectOptions(screen.getByLabelText('界面语言'), 'en')
  expect(screen.getByLabelText('Service URL')).toHaveValue('https://example.test')
  ui.unmount()
  setup()
  expect(screen.getByLabelText('Language')).toHaveValue('en')
})
it('works in memory when browser storage is denied', async () => {
  vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
    throw Error()
  })
  vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
    throw Error()
  })
  setup()
  await userEvent.selectOptions(screen.getByLabelText('Language'), 'zh-CN')
  expect(screen.getByText(/仅本次生效/)).toBeVisible()
})
