import { z } from 'zod'
import { getJSON, send, invalid, type Transport } from './client'
import { cancelled } from './errors'
import { executionEndpoints } from './executions'
const str = z.string().min(1),
  count = z.number().int().nonnegative(),
  time = z.iso.datetime({ offset: true })
export const statuses = [
  'pending',
  'running',
  'cancel_requested',
  'succeeded',
  'failed',
  'cancelled',
]
export const terminal = (status: string) => ['succeeded', 'failed', 'cancelled'].includes(status)
const times = { created_at: time, started_at: time.optional(), finished_at: time.optional() }
export const row = z.object({
  task_id: str,
  agent_type: str,
  agent_version: str,
  status: str,
  attempt_count: count,
  version: count,
  updated_at: time,
  ...times,
})
export const page = z.object({ tasks: z.array(row), next_cursor: str.optional() })
export const detail = row.extend({
  schema_version: str,
  error_code: str.optional(),
  current_attempt_id: str.optional(),
  input: str.refine((v) => v !== 'null'),
  config: str.refine((v) => v.startsWith('{')),
  execution_policy: z.object({
    priority: z.number().int(),
    max_attempts: count,
    timeout_seconds: count,
    deadline_at: time.optional(),
  }),
})
export const attempt = z.object({
  task_id: str,
  attempt_id: str,
  attempt_number: count,
  worker_id: str.optional(),
  run_id: str.optional(),
  status: str,
  error_code: z.string().optional(),
  error_message: z.string().optional(),
  resume_checkpoint_id: z.string().optional(),
  ...times,
})
export const event = z.object({
  task_id: str,
  event_id: str,
  sequence: count.min(1),
  event_type: str,
  created_at: time,
  payload: z.unknown().refine((v) => v !== undefined),
})
const result = z.object({ task_id: str, attempt_id: str, result: str, created_at: time })
export type Task = z.infer<typeof detail>
export type TaskRow = z.infer<typeof row>
export type TaskEvent = z.infer<typeof event>
export type ListParams = { status: string; limit: number; cursor: string }
function path(id: string): `/tasks/${string}` {
  if (!id || id === '.' || id === '..') throw invalid()
  return `/tasks/${encodeURIComponent(id)}`
}
export function ownerAPI(base: Transport, unauthorized: () => void) {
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
  const one = <T extends { task_id: string }>(id: string, data: T) => {
    if (data.task_id !== id) throw invalid()
    return data
  }
  return {
    signal: base.signal,
    ...executionEndpoints(call, path),
    listTasks: (params: ListParams, s?: AbortSignal) =>
      call(s, async (t) => {
        const q = new URLSearchParams({ limit: String(params.limit) })
        if (params.status) q.set('status', params.status)
        if (params.cursor) q.set('cursor', params.cursor)
        return (await getJSON(t, `/tasks?${q}`, page)).data
      }),
    getTask: (id: string, s?: AbortSignal) =>
      call(s, async (t) => one(id, (await getJSON(t, path(id), detail, {}, true)).data)),
    createTask: (body: string, key: string, s?: AbortSignal) =>
      call(s, (t) => getJSON(t, '/tasks', row, { post: true, body, key })),
    cancelTask: (id: string, s?: AbortSignal) =>
      call(s, async (t) =>
        one(id, (await getJSON(t, `${path(id)}/cancel`, row, { post: true })).data),
      ),
    attempts: (id: string, s?: AbortSignal) =>
      call(s, async (t) =>
        (
          await getJSON(t, `${path(id)}/attempts`, z.object({ attempts: z.array(attempt) }))
        ).data.attempts.map((a) => one(id, a)),
      ),
    result: (id: string, s?: AbortSignal) =>
      call(s, async (t) =>
        one(id, (await getJSON(t, `${path(id)}/result`, result, {}, true)).data),
      ),
    events: (id: string, after: number, s?: AbortSignal) =>
      call(s, async (t) =>
        (
          await getJSON(
            t,
            `${path(id)}/events?after=${after}&limit=100`,
            z.object({ events: z.array(event) }),
          )
        ).data.events.map((e) => one(id, e)),
      ),
    stream: (
      id: string,
      after: number,
      reconnect: boolean,
      s: AbortSignal,
      consume: (reader: ReadableStreamDefaultReader<Uint8Array>, beat: () => void) => Promise<void>,
    ) =>
      call(s, (t) =>
        send(
          t,
          `${path(id)}/events/stream?after=${after}`,
          { stream: true, last: reconnect ? after : undefined },
          async (res, beat) => {
            if (
              !res.body ||
              !/^text\/event-stream(?:;|$)/i.test(res.headers.get('content-type') ?? '')
            ) {
              await res.body?.cancel()
              throw invalid()
            }
            beat()
            const reader = res.body.getReader()
            try {
              await consume(reader, beat)
            } finally {
              await reader.cancel().catch(() => {})
              reader.releaseLock()
            }
          },
        ),
      ),
  }
}
export type OwnerAPI = ReturnType<typeof ownerAPI>
