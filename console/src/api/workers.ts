import { z } from 'zod'
import { getJSON, invalid, type Transport } from './client'
import { APIError, cancelled } from './errors'
import { adminSessionSchema, observabilityEndpoints } from './observability'

const str = z.string().min(1)
const count = z.number().int().nonnegative()
const time = z.iso.datetime({ offset: true })

export const workerStatuses = ['active', 'draining', 'offline'] as const
export type WorkerStatus = (typeof workerStatuses)[number]

export const workerCapabilitySchema = z.object({
  agent_type: str,
  agent_version: str,
  schema_version: str,
})

export const workerSummarySchema = z.object({
  worker_id: str,
  registration_id: str,
  status: z.enum(workerStatuses),
  registered_at: time,
  last_heartbeat_at: time,
  heartbeat_expired: z.boolean(),
  max_concurrency: count,
  active_lease_count: count,
  capabilities: z.array(workerCapabilitySchema),
})

export const workerPoolSummarySchema = z.object({
  observed_at: time,
  total: count,
  active: count,
  idle: count,
  busy: count,
  draining: count,
  unavailable: count,
  permissions: z.array(str),
})

export const workerListPageSchema = z.object({
  observed_at: time,
  workers: z.array(workerSummarySchema),
  next_cursor: str.optional(),
})

export const adminLeaseSummarySchema = z.object({
  task_id: str,
  attempt_id: str,
  expires_at: time,
})

export const workerDetailSchema = z.object({
  observed_at: time,
  worker: workerSummarySchema,
  leases: z.array(adminLeaseSummarySchema),
})

export const adminAttemptSummarySchema = z.object({
  task_id: str,
  attempt_id: str,
  attempt_number: count,
  status: str,
  created_at: time,
  run_id: str.optional(),
  started_at: time.optional(),
  finished_at: time.optional(),
  error_code: z.string().optional(),
})

export const workerAttemptsPageSchema = z.object({
  attempts: z.array(adminAttemptSummarySchema),
  next_cursor: str.optional(),
})

export const heartbeatSampleSchema = z.object({
  received_at: time,
  registration_id: str,
  registered_at: time,
  status: z.enum(workerStatuses),
})

export const workerHeartbeatsPageSchema = z.object({
  heartbeats: z.array(heartbeatSampleSchema),
  next_cursor: str.optional(),
  retention_seconds: count,
  collection_started_at: time,
})

export const drainResultSchema = z.object({
  observed_at: time,
  worker: workerSummarySchema,
  changed: z.boolean(),
})

export type WorkerCapability = z.infer<typeof workerCapabilitySchema>
export type WorkerSummary = z.infer<typeof workerSummarySchema>
export type WorkerPoolSummary = z.infer<typeof workerPoolSummarySchema>
export type WorkerListPage = z.infer<typeof workerListPageSchema>
export type AdminLeaseSummary = z.infer<typeof adminLeaseSummarySchema>
export type WorkerDetail = z.infer<typeof workerDetailSchema>
export type AdminAttemptSummary = z.infer<typeof adminAttemptSummarySchema>
export type WorkerAttemptsPage = z.infer<typeof workerAttemptsPageSchema>
export type HeartbeatSample = z.infer<typeof heartbeatSampleSchema>
export type WorkerHeartbeatsPage = z.infer<typeof workerHeartbeatsPageSchema>
export type DrainResult = z.infer<typeof drainResultSchema>

export type WorkerListParams = {
  status: string
  agentType: string
  limit: number
  cursor: string
}

export type HistoryPageParams = {
  limit: number
  cursor: string
}

function workerPath(id: string): `/admin/workers/${string}` {
  if (!id || id === '.' || id === '..') throw invalid()
  return `/admin/workers/${encodeURIComponent(id)}`
}

export async function probeOperator(transport: Transport) {
  try {
    const { data, requestID } = await getJSON(transport, '/admin/session', adminSessionSchema)
    return { requestID, summary: { permissions: data.permissions } }
  } catch (err) {
    // Only fall back to legacy /admin/worker-summary when /admin/session is absent (404).
    // Never fall back on 401 or 403.
    if (err instanceof APIError && err.status === 404 && err.code === 'not_found') {
      const { data, requestID } = await getJSON(
        transport,
        '/admin/worker-summary',
        workerPoolSummarySchema,
      )
      return { requestID, summary: { permissions: data.permissions } }
    }
    throw err
  }
}

export function adminAPI(base: Transport, unauthorized: () => void) {
  const call = async <T>(signal: AbortSignal | undefined, fn: (t: Transport) => Promise<T>) => {
    const t = { ...base, signal: signal ? AbortSignal.any([base.signal, signal]) : base.signal }
    try {
      if (t.signal.aborted) throw cancelled()
      const data = await fn(t)
      if (t.signal.aborted) throw cancelled()
      return data
    } catch (e) {
      if (t.signal.aborted) throw cancelled()
      if (e instanceof Error && 'status' in e && e.status === 401) unauthorized()
      throw e
    }
  }

  return {
    signal: base.signal,
    ...observabilityEndpoints(call),
    summary: (s?: AbortSignal) =>
      call(s, async (t) => (await getJSON(t, '/admin/worker-summary', workerPoolSummarySchema)).data),
    listWorkers: (params: WorkerListParams, s?: AbortSignal) =>
      call(s, async (t) => {
        const q = new URLSearchParams({ limit: String(params.limit) })
        if (params.status) q.set('status', params.status)
        if (params.agentType) q.set('agent_type', params.agentType)
        if (params.cursor) q.set('cursor', params.cursor)
        return (await getJSON(t, `/admin/workers?${q}`, workerListPageSchema)).data
      }),
    getWorker: (id: string, s?: AbortSignal) =>
      call(s, async (t) => {
        const res = (await getJSON(t, workerPath(id), workerDetailSchema)).data
        if (res.worker.worker_id !== id) throw invalid()
        return res
      }),
    listAttempts: (id: string, params: HistoryPageParams, s?: AbortSignal) =>
      call(s, async (t) => {
        const q = new URLSearchParams({ limit: String(params.limit) })
        if (params.cursor) q.set('cursor', params.cursor)
        return (await getJSON(t, `${workerPath(id)}/attempts?${q}`, workerAttemptsPageSchema)).data
      }),
    listHeartbeats: (id: string, params: HistoryPageParams, s?: AbortSignal) =>
      call(s, async (t) => {
        const q = new URLSearchParams({ limit: String(params.limit) })
        if (params.cursor) q.set('cursor', params.cursor)
        return (await getJSON(t, `${workerPath(id)}/heartbeats?${q}`, workerHeartbeatsPageSchema))
          .data
      }),
    drainWorker: (id: string, expectedRegistrationID: string, s?: AbortSignal) =>
      call(s, async (t) => {
        const res = (
          await getJSON(t, `${workerPath(id)}/drain`, drainResultSchema, {
            post: true,
            body: JSON.stringify({ expected_registration_id: expectedRegistrationID }),
          })
        ).data
        if (res.worker.worker_id !== id) throw invalid()
        return res
      }),
  }
}

export type AdminAPI = ReturnType<typeof adminAPI>
