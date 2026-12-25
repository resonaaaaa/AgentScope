import { describe, expect, it, vi } from 'vitest'
import { createQueryClient } from '@/app/query-client'
import { ConnectionController } from './controller'
import { APIError } from '@/api/errors'

describe('ConnectionController admin session isolation', () => {
  it('connects admin independently without requiring owner session', async () => {
    const qc = createQueryClient()
    const ownerProbe = vi.fn()
    const operatorProbe = vi.fn().mockResolvedValue({
      requestID: 'req-op-1',
      summary: {
        observed_at: '2026-12-25T10:00:00Z',
        total: 0,
        active: 0,
        idle: 0,
        busy: 0,
        draining: 0,
        unavailable: 0,
        permissions: ['workers:read'],
      },
    })
    const ctrl = new ConnectionController(qc, 'http://127.0.0.1:8080', ownerProbe, operatorProbe)
    await ctrl.testAdmin('op-read-tok')

    const snap = ctrl.snapshot()
    expect(snap.status).toBe('Disconnected')
    expect(snap.admin.status).toBe('Connected')
    expect(snap.admin.permissions).toEqual(['workers:read'])
    expect(ctrl.adminOperations(snap.admin.session)).toBeDefined()
    expect(ownerProbe).not.toHaveBeenCalled()
  })

  it('clears admin cache on admin 401 without dropping owner session or owner cache', async () => {
    const qc = createQueryClient()
    const ownerProbe = vi.fn().mockResolvedValue({ requestID: 'req-owner-1' })
    const operatorProbe = vi
      .fn()
      .mockResolvedValueOnce({
        requestID: 'req-op-1',
        summary: {
          observed_at: '2026-12-25T10:00:00Z',
          total: 1,
          active: 1,
          idle: 1,
          busy: 0,
          draining: 0,
          unavailable: 0,
          permissions: ['workers:read'],
        },
      })
      .mockRejectedValueOnce(new APIError(401, 'unauthorized', 'bad token'))

    const ctrl = new ConnectionController(qc, 'http://127.0.0.1:8080', ownerProbe, operatorProbe)
    await ctrl.test('owner-tok')
    await ctrl.testAdmin('op-tok-1')

    qc.setQueryData(['tasks', ctrl.snapshot().session, {}], { tasks: [] })
    qc.setQueryData(['admin:workers', ctrl.snapshot().admin.session, {}], { workers: [] })

    await ctrl.testAdmin('op-tok-bad')

    const snap = ctrl.snapshot()
    expect(snap.status).toBe('Connected')
    expect(ctrl.operations(snap.session)).toBeDefined()
    expect(qc.getQueryData(['tasks', snap.session, {}])).toEqual({ tasks: [] })

    expect(snap.admin.status).toBe('Unauthorized')
    expect(ctrl.adminOperations(snap.admin.session)).toBeUndefined()
    expect(qc.getQueriesData({ predicate: (q) => String(q.queryKey[0]).startsWith('admin:') })).toEqual([])
  })

  it('clears both owner and admin sessions when switching runtime address', async () => {
    const qc = createQueryClient()
    const ownerProbe = vi.fn().mockResolvedValue({ requestID: 'req-owner-1' })
    const operatorProbe = vi.fn().mockResolvedValue({
      requestID: 'req-op-1',
      summary: {
        observed_at: '2026-12-25T10:00:00Z',
        total: 0,
        active: 0,
        idle: 0,
        busy: 0,
        draining: 0,
        unavailable: 0,
        permissions: ['workers:read'],
      },
    })
    const ctrl = new ConnectionController(qc, 'http://127.0.0.1:8080', ownerProbe, operatorProbe)
    await ctrl.test('owner-tok')
    await ctrl.testAdmin('op-tok')

    ctrl.save('http://127.0.0.1:9090')
    const snap = ctrl.snapshot()
    expect(snap.status).toBe('Disconnected')
    expect(snap.admin.status).toBe('Disconnected')
  })
})
