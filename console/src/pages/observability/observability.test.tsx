import { describe, expect, it, vi } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { QueryClientProvider } from '@tanstack/react-query'
import { LanguageProvider } from '@/i18n'
import { createQueryClient } from '@/app/query-client'
import { ConnectionContext } from '@/app/connection'
import { ConnectionController } from '@/app/connection/controller'
import { Component as ObservabilityPage } from './index'

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json', 'X-Request-ID': 'req-obs-test' },
  })
}

async function renderObservability(
  initialEntry: string,
  permissions: string[] = ['observability:read'],
) {
  const qc = createQueryClient()
  const operatorProbe = vi.fn().mockResolvedValue({
    requestID: 'req-op',
    summary: { permissions },
  })
  const ctrl = new ConnectionController(qc, 'http://127.0.0.1:8080', vi.fn(), operatorProbe)
  if (permissions.length > 0) {
    await ctrl.testAdmin('op-obs-tok')
  }

  return render(
    <LanguageProvider>
      <QueryClientProvider client={qc}>
        <ConnectionContext.Provider value={ctrl}>
          <MemoryRouter initialEntries={[initialEntry]}>
            <Routes>
              <Route path="/observability" element={<ObservabilityPage />} />
            </Routes>
          </MemoryRouter>
        </ConnectionContext.Provider>
      </QueryClientProvider>
    </LanguageProvider>,
  )
}

describe('Observability page', () => {
  it('renders health, snapshot, metrics trends, and trace lookup for observability:read operator', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = String(input)
      if (url.endsWith('/health/live') || url.endsWith('/health/ready')) {
        return new Response('', { status: 200 })
      }
      if (url.endsWith('/v1/admin/observability/health')) {
        return jsonResponse({
          observed_at: '2026-12-25T19:00:00Z',
          instance_id: 'rt-inst-1',
          deployment_env: 'staging',
          components: {
            mysql: { status: 'healthy', checked_at: '2026-12-25T19:00:00Z' },
            dispatcher: { status: 'healthy', checked_at: '2026-12-25T19:00:00Z' },
            metrics: { status: 'healthy', checked_at: '2026-12-25T19:00:00Z' },
          },
          dispatcher: {
            status: 'healthy',
            last_poll_completed_at: '2026-12-25T18:59:59Z',
            last_success_at: '2026-12-25T18:59:59Z',
            consecutive_errors: 0,
            last_batch_size: 2,
          },
        })
      }
      if (url.endsWith('/v1/admin/observability/snapshot')) {
        return jsonResponse({
          observed_at: '2026-12-25T19:00:00Z',
          deployment_env: 'staging',
          scope: 'deployment',
          worker_pool: {
            available: true,
            active_workers: 2,
            draining_workers: 0,
            unavailable_workers: 0,
            total_slots: 4,
            used_slots: 1,
            utilization: 0.25,
          },
          outbox: {
            available: true,
            pending: 2,
            claimed: 1,
            failed: 0,
            undelivered_total: 3,
            oldest_pending_age_seconds: 1.5,
          },
        })
      }
      if (url.includes('/v1/admin/observability/metrics')) {
        return jsonResponse({
          group: 'tasks',
          window: '15m',
          deployment_env: 'staging',
          start: '2026-12-25T18:45:00Z',
          end: '2026-12-25T19:00:00Z',
          step_seconds: 15,
          series: [
            {
              name: 'tasks.pending',
              unit: 'tasks',
              status: 'ok',
              sampled_at: '2026-12-25T19:00:00Z',
              points: [
                { timestamp: '2026-12-25T18:45:00Z', value: 2 },
                { timestamp: '2026-12-25T18:45:15Z', value: null },
                { timestamp: '2026-12-25T19:00:00Z', value: 4 },
              ],
            },
            {
              name: 'tasks.success_rate',
              unit: 'ratio',
              status: 'stale',
              reason_code: 'samples_stale',
              sampled_at: '2026-12-25T18:46:00Z',
              points: [
                { timestamp: '2026-12-25T18:45:00Z', value: 1 },
                { timestamp: '2026-12-25T19:00:00Z', value: null },
              ],
            },
          ],
        })
      }
      return jsonResponse({ error: 'not_found' }, 404)
    })

    await renderObservability('/observability', ['observability:read'])
    expect(await screen.findByText('rt-inst-1')).toBeInTheDocument()
    expect(await screen.findByText('25.0%')).toBeInTheDocument()
    expect(await screen.findByText('tasks.pending')).toBeInTheDocument()
    expect(await screen.findByText(/ingestion is stale/i)).toBeInTheDocument()

    // Validate trace input rejection for invalid trace ID
    const traceInput = screen.getByLabelText('Trace ID')
    fireEvent.change(traceInput, { target: { value: 'bad-trace' } })
    expect(await screen.findByText(/Invalid Trace ID/i)).toBeInTheDocument()
    fetchMock.mockRestore()
  })

  it('denies metrics and snapshot when operator lacks observability:read permission', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockImplementation(async () => {
      return new Response('', { status: 200 })
    })
    await renderObservability('/observability', ['workers:read'])
    expect(
      await screen.findByText(/does not have observability:read permission/i),
    ).toBeInTheDocument()
    fetchMock.mockRestore()
  })
})
