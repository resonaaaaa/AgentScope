import { z } from 'zod'
import { getJSON, type Transport } from './client'

const str = z.string().min(1)
const count = z.number().int().nonnegative()
const time = z.iso.datetime({ offset: true })

export const metricsGroups = ['tasks', 'attempts', 'workers', 'outbox', 'sse'] as const
export type MetricsGroup = (typeof metricsGroups)[number]

export const metricsWindows = ['15m', '1h', '6h', '24h'] as const
export type MetricsWindow = (typeof metricsWindows)[number]

export const adminSessionSchema = z.object({
  operator_id: str,
  permissions: z.array(str),
})

export const componentHealthSchema = z.object({
  status: str,
  checked_at: time,
  reason_code: z.string().optional(),
})

export const dispatcherProgressSchema = z.object({
  status: str,
  started_at: time.optional(),
  last_poll_completed_at: time.optional(),
  last_success_at: time.optional(),
  consecutive_errors: count,
  last_batch_size: count,
  reason_code: z.string().optional(),
})

export const observabilityHealthSchema = z.object({
  observed_at: time,
  instance_id: str,
  deployment_env: str,
  components: z.record(z.string(), componentHealthSchema),
  dispatcher: dispatcherProgressSchema,
})

export const workerPoolCapacitySchema = z.object({
  available: z.boolean(),
  reason_code: z.string().optional(),
  active_workers: count,
  draining_workers: count,
  unavailable_workers: count,
  total_slots: count,
  used_slots: count,
  utilization: z.number().nullable().optional(),
})

export const outboxBacklogSchema = z.object({
  available: z.boolean(),
  reason_code: z.string().optional(),
  pending: count,
  claimed: count,
  failed: count,
  undelivered_total: count,
  oldest_pending_age_seconds: z.number().nullable().optional(),
})

export const observabilitySnapshotSchema = z.object({
  observed_at: time,
  deployment_env: str,
  scope: str,
  worker_pool: workerPoolCapacitySchema,
  outbox: outboxBacklogSchema,
})

export const metricPointSchema = z.object({
  timestamp: time,
  value: z.number().nullable(),
})

export const metricSeriesSchema = z.object({
  name: str,
  unit: z.string(),
  status: str,
  reason_code: z.string().optional(),
  sampled_at: time.optional(),
  points: z.array(metricPointSchema),
})

export const metricsResponseSchema = z.object({
  group: str,
  window: str,
  deployment_env: str,
  start: time,
  end: time,
  step_seconds: count,
  series: z.array(metricSeriesSchema),
})

export type AdminSessionDTO = z.infer<typeof adminSessionSchema>
export type ComponentHealth = z.infer<typeof componentHealthSchema>
export type DispatcherProgress = z.infer<typeof dispatcherProgressSchema>
export type ObservabilityHealth = z.infer<typeof observabilityHealthSchema>
export type ObservabilitySnapshot = z.infer<typeof observabilitySnapshotSchema>
export type MetricSeries = z.infer<typeof metricSeriesSchema>
export type MetricsResponse = z.infer<typeof metricsResponseSchema>

type Caller = <T>(signal: AbortSignal | undefined, fn: (t: Transport) => Promise<T>) => Promise<T>

export function observabilityEndpoints(call: Caller) {
  return {
    observabilityHealth: (s?: AbortSignal) =>
      call(
        s,
        async (t) =>
          (await getJSON(t, '/admin/observability/health', observabilityHealthSchema)).data,
      ),
    observabilitySnapshot: (s?: AbortSignal) =>
      call(
        s,
        async (t) =>
          (await getJSON(t, '/admin/observability/snapshot', observabilitySnapshotSchema)).data,
      ),
    observabilityMetrics: (group: MetricsGroup, window: MetricsWindow, s?: AbortSignal) =>
      call(s, async (t) => {
        const q = new URLSearchParams({ group, window })
        return (await getJSON(t, `/admin/observability/metrics?${q}`, metricsResponseSchema)).data
      }),
  }
}
