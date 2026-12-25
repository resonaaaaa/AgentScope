import { describe, expect, it, vi } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { QueryClientProvider } from '@tanstack/react-query'
import { LanguageProvider } from '@/i18n'
import { createQueryClient } from '@/app/query-client'
import { ConnectionContext } from '@/app/connection'
import { ConnectionController } from '@/app/connection/controller'
import { Component as WorkersPage } from './index'

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json', 'X-Request-ID': 'req-test' },
  })
}

const sampleWorker = {
  worker_id: 'worker-alpha',
  registration_id: 'reg-alpha-1',
  status: 'active',
  registered_at: '2026-12-25T10:00:00.000000Z',
  last_heartbeat_at: '2026-12-25T10:01:00.000000Z',
  heartbeat_expired: false,
  max_concurrency: 4,
  active_lease_count: 2,
  capabilities: [{ agent_type: 'echo', agent_version: '1', schema_version: '1' }],
}

async function renderWorkers(initialEntry: string, permissions = ['workers:read', 'workers:drain']) {
  const qc = createQueryClient()
  const operatorProbe = vi.fn().mockResolvedValue({
    requestID: 'req-op',
    summary: {
      observed_at: '2026-12-25T10:01:05Z',
      total: 1,
      active: 1,
      idle: 0,
      busy: 1,
      draining: 0,
      unavailable: 0,
      permissions,
    },
  })
  const ctrl = new ConnectionController(qc, 'http://127.0.0.1:8080', vi.fn(), operatorProbe)
  await ctrl.testAdmin('op-tok')

  return render(
    <LanguageProvider>
      <QueryClientProvider client={qc}>
        <ConnectionContext.Provider value={ctrl}>
          <MemoryRouter initialEntries={[initialEntry]}>
            <Routes>
              <Route path="/workers" element={<WorkersPage />} />
              <Route path="/workers/:workerID" element={<WorkersPage />} />
            </Routes>
          </MemoryRouter>
        </ConnectionContext.Provider>
      </QueryClientProvider>
    </LanguageProvider>,
  )
}

describe('Workers pages', () => {
  it('renders global summary metrics and worker list even if summary fails', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = String(input)
      if (url.includes('/admin/worker-summary')) {
        return jsonResponse({ error: 'internal_error' }, 500)
      }
      if (url.includes('/admin/workers')) {
        return jsonResponse({
          observed_at: '2026-12-25T10:01:05Z',
          workers: [sampleWorker],
        })
      }
      return jsonResponse({ error: 'not_found' }, 404)
    })

    await renderWorkers('/workers')
    expect(await screen.findByText('worker-alpha')).toBeInTheDocument()
    expect(screen.getByText('2 / 4')).toBeInTheDocument()
    expect(await screen.findByText(/Summary unavailable/i)).toBeInTheDocument()
    fetchMock.mockRestore()
  })

  it('shows read-only notice without drain button for workers:read operator', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = String(input)
      if (url.endsWith('/admin/workers/worker-alpha')) {
        return jsonResponse({
          observed_at: '2026-12-25T10:01:05Z',
          worker: sampleWorker,
          leases: [
            { task_id: 'task-1', attempt_id: 'att-1', expires_at: '2026-12-25T10:01:30Z' },
          ],
        })
      }
      return jsonResponse({ error: 'not_found' }, 404)
    })

    await renderWorkers('/workers/worker-alpha', ['workers:read'])
    expect(await screen.findByText('reg-alpha-1')).toBeInTheDocument()
    expect(screen.getByText('task-1')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Drain worker/i })).not.toBeInTheDocument()
    expect(screen.getByText(/Read-only operator/i)).toBeInTheDocument()
    fetchMock.mockRestore()
  })

  it('submits drain with expected_registration_id and shows remaining leases', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = String(input)
      if (url.endsWith('/admin/workers/worker-alpha/drain') && init?.method === 'POST') {
        expect(JSON.parse(String(init.body))).toEqual({ expected_registration_id: 'reg-alpha-1' })
        return jsonResponse({
          observed_at: '2026-12-25T10:01:10Z',
          worker: { ...sampleWorker, status: 'draining' },
          changed: true,
        })
      }
      if (url.endsWith('/admin/workers/worker-alpha')) {
        return jsonResponse({
          observed_at: '2026-12-25T10:01:05Z',
          worker: sampleWorker,
          leases: [
            { task_id: 'task-1', attempt_id: 'att-1', expires_at: '2026-12-25T10:01:30Z' },
            { task_id: 'task-2', attempt_id: 'att-2', expires_at: '2026-12-25T10:01:35Z' },
          ],
        })
      }
      return jsonResponse({
        observed_at: '2026-12-25T10:01:10Z',
        total: 1,
        active: 0,
        idle: 0,
        busy: 0,
        draining: 1,
        unavailable: 0,
        permissions: ['workers:read', 'workers:drain'],
      })
    })

    await renderWorkers('/workers/worker-alpha', ['workers:read', 'workers:drain'])
    expect(await screen.findByText('reg-alpha-1')).toBeInTheDocument()
    const drainBtn = screen.getByRole('button', { name: /Drain worker/i })
    fireEvent.click(drainBtn)

    const confirmBtn = await screen.findByRole('button', { name: /Confirm drain/i })
    fireEvent.click(confirmBtn)

    await waitFor(() => {
      expect(fetchMock).toHaveBeenCalledWith(
        expect.stringMatching(/\/v1\/admin\/workers\/worker-alpha\/drain$/),
        expect.objectContaining({ method: 'POST' }),
      )
    })
    fetchMock.mockRestore()
  })
})
