import { describe, expect, it, vi } from 'vitest'
import { adminAPI, probeOperator } from './workers'
import { APIError } from './errors'

function jsonResponse(body: unknown, status = 200, requestID = 'req-admin-1') {
  return new Response(JSON.stringify(body), {
    status,
    headers: {
      'Content-Type': 'application/json',
      'X-Request-ID': requestID,
    },
  })
}

const sampleWorker = {
  worker_id: 'worker-a',
  registration_id: 'reg-1',
  status: 'active',
  registered_at: '2026-12-25T10:00:00.123456Z',
  last_heartbeat_at: '2026-12-25T10:01:00.000000Z',
  heartbeat_expired: false,
  max_concurrency: 4,
  active_lease_count: 1,
  capabilities: [{ agent_type: 'echo', agent_version: '1', schema_version: '1' }],
}

describe('worker admin API', () => {
  it('probes operator via /v1/admin/session first and falls back to /v1/admin/worker-summary only on 404', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      jsonResponse({
        operator_id: 'ops-viewer',
        permissions: ['workers:read', 'observability:read'],
      }),
    )
    const ac = new AbortController()
    const res = await probeOperator({ origin: 'http://localhost:8080', token: 'op-tok', signal: ac.signal })
    expect(res.requestID).toBe('req-admin-1')
    expect(res.summary.permissions).toEqual(['workers:read', 'observability:read'])
    expect(fetchMock).toHaveBeenCalledWith(
      'http://localhost:8080/v1/admin/session',
      expect.objectContaining({
        method: 'GET',
        headers: expect.objectContaining({ Authorization: 'Bearer op-tok' }),
      }),
    )

    fetchMock
      .mockResolvedValueOnce(jsonResponse({ error: 'not_found' }, 404))
      .mockResolvedValueOnce(
        jsonResponse({
          observed_at: '2026-12-25T10:01:05Z',
          total: 1,
          active: 1,
          idle: 0,
          busy: 1,
          draining: 0,
          unavailable: 0,
          permissions: ['workers:read', 'workers:drain'],
        }),
      )
    const legacy = await probeOperator({ origin: 'http://localhost:8080', token: 'op-tok', signal: ac.signal })
    expect(legacy.summary.permissions).toEqual(['workers:read', 'workers:drain'])

    fetchMock.mockResolvedValueOnce(jsonResponse({ error: 'unauthorized' }, 401))
    await expect(
      probeOperator({ origin: 'http://localhost:8080', token: 'bad-tok', signal: ac.signal }),
    ).rejects.toMatchObject({ status: 401 })
    fetchMock.mockRestore()
  })

  it('calls unauthorized on 401 but preserves session on 403 and maps 409 conflicts', async () => {
    const unauthorized = vi.fn()
    const ac = new AbortController()
    const api = adminAPI(
      { origin: 'http://localhost:8080', token: 'op-tok', signal: ac.signal },
      unauthorized,
    )

    const fetchMock = vi.spyOn(globalThis, 'fetch')
    fetchMock.mockResolvedValueOnce(jsonResponse({ error: 'forbidden' }, 403))
    await expect(api.drainWorker('worker-a', 'reg-1')).rejects.toMatchObject({
      status: 403,
      code: 'forbidden',
    })
    expect(unauthorized).not.toHaveBeenCalled()

    fetchMock.mockResolvedValueOnce(jsonResponse({ error: 'worker_registration_changed' }, 409))
    await expect(api.drainWorker('worker-a', 'reg-old')).rejects.toBeInstanceOf(APIError)
    expect(unauthorized).not.toHaveBeenCalled()

    fetchMock.mockResolvedValueOnce(jsonResponse({ error: 'unauthorized' }, 401))
    await expect(api.summary()).rejects.toMatchObject({ status: 401, code: 'unauthorized' })
    expect(unauthorized).toHaveBeenCalledTimes(1)

    fetchMock.mockResolvedValueOnce(
      jsonResponse({
        observed_at: '2026-12-25T10:02:00Z',
        worker: { ...sampleWorker, status: 'draining' },
        changed: true,
      }),
    )
    const drained = await api.drainWorker('worker-a', 'reg-1')
    expect(drained.changed).toBe(true)
    expect(drained.worker.status).toBe('draining')
    fetchMock.mockRestore()
  })
})
