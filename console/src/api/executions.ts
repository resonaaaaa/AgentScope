import { z } from 'zod'
import { getJSON, invalid, type Transport } from './client'

const str = z.string().min(1)
const count = z.number().int().nonnegative()
const time = z.iso.datetime({ offset: true })
const uintStr = z.string().regex(/^\d+$/)

export const executionLeaseSchema = z.object({
  renewed_at: time,
  expires_at: time,
})

export const executionTaskSchema = z.object({
  task_id: str,
  agent_type: str,
  agent_version: str,
  schema_version: str,
  status: str,
  version: count,
  attempt_count: count,
  created_at: time,
  updated_at: time,
  started_at: time.optional(),
  finished_at: time.optional(),
  error_code: z.string().optional(),
  selected_checkpoint_id: z.string().optional(),
  trace_id: z.string().optional(),
})

export const executionAttemptSchema = z.object({
  attempt_id: str,
  attempt_number: count,
  status: str,
  worker_id: str.optional(),
  run_id: str.optional(),
  created_at: time,
  started_at: time.optional(),
  finished_at: time.optional(),
  error_code: z.string().optional(),
  resume_checkpoint_id: z.string().optional(),
  resumed_at: time.optional(),
  trace_id: z.string().optional(),
  current_lease: executionLeaseSchema.optional(),
})

export const executionSummarySchema = z.object({
  observed_at: time,
  task: executionTaskSchema,
  attempts: z.array(executionAttemptSchema),
})

export const runProjectionMetaSchema = z.object({
  run_id: str,
  recording_version: count,
  started_at: time,
  finished_at: time.optional(),
  status: str,
  complete: z.boolean(),
  missing_run_end: z.boolean(),
  last_sequence: uintStr,
})

export const inspectSummarySchema = z.object({
  model_calls: count,
  tool_calls: count,
  pending: count,
  failures: count,
  business_failures: count,
})

export const usageCallSchema = z.object({
  start_sequence: uintStr,
  final_at_sequence: uintStr.optional(),
  frame_at_sequence: uintStr.optional(),
  final_tokens: z.number().int(),
  observed_tokens: z.number().int(),
  conflict: z.boolean(),
})

export const usageSummarySchema = z.object({
  status: str,
  confirmed_tokens: z.number().int(),
  observed_tokens: z.number().int(),
  missing_calls: count,
  invalid: z.boolean(),
  calls: z.array(usageCallSchema),
})

export const attemptRunSummarySchema = z.object({
  observed_at: time,
  attempt_id: str,
  run_id: str.optional(),
  recording_state: z.enum([
    'unbound',
    'disabled',
    'not_found',
    'unavailable',
    'corrupt',
    'budget_exceeded',
    'in_progress',
    'incomplete',
    'complete',
  ]),
  through_sequence: uintStr.optional(),
  run: runProjectionMetaSchema.optional(),
  inspect: inspectSummarySchema.optional(),
  usage: usageSummarySchema.optional(),
  diagnostic_code: z.string().optional(),
})

export const runEventSummarySchema = z.object({
  sequence: uintStr,
  event_id: str,
  kind: str,
  at: time,
  payload_bytes: count,
  call_start_sequence: uintStr.optional(),
  call_kind: z.string().optional(),
})

export const runEventsPageSchema = z.object({
  run_id: str,
  through_sequence: uintStr,
  events: z.array(runEventSummarySchema),
  next_after: uintStr.optional(),
})

export const runCallSummarySchema = z.object({
  kind: str,
  status: str,
  start_sequence: uintStr,
  end_sequence: uintStr.optional(),
  started_at: time,
  finished_at: time.optional(),
  source_start_sequence: uintStr.optional(),
  declaration_index: count.optional(),
  declarations: count.optional(),
  stream: z.boolean(),
  frame_count: count,
  frame_sequences: z.array(uintStr).optional(),
  tool_name: z.string().optional(),
  error_kind: z.string().optional(),
  error_code: z.string().optional(),
  failure_stage: z.string().optional(),
  prefix: z.string().optional(),
})

export const runCallsPageSchema = z.object({
  run_id: str,
  through_sequence: uintStr,
  calls: z.array(runCallSummarySchema),
  next_after: uintStr.optional(),
})

export const checkpointMetadataSchema = z.object({
  checkpoint_id: str,
  task_id: str,
  attempt_id: str,
  sequence: count,
  agent_type: str,
  agent_version: str,
  schema_version: str,
  state_bytes: count.optional(),
  created_at: time,
})

export const checkpointsPageSchema = z.object({
  checkpoints: z.array(checkpointMetadataSchema),
})

export const effectSummarySchema = z.object({
  effect_id: str,
  task_id: str,
  business_key_preview: z.string(),
  attempt_id: str,
  created_at: time,
  status: str,
  output_bytes: count,
})

export const effectsPageSchema = z.object({
  effects: z.array(effectSummarySchema),
  next_cursor: str.optional(),
  access_history_started_at: time,
})

export const effectAccessSchema = z.object({
  access_seq: uintStr,
  task_id: str,
  attempt_id: str,
  effect_id: str.optional(),
  action: str,
  outcome: str,
  created_at: time,
})

export const effectAccessesPageSchema = z.object({
  accesses: z.array(effectAccessSchema),
  next_cursor: str.optional(),
  access_history_started_at: time,
})

export const previewResponseSchema = z.object({
  resource_type: str,
  field: str,
  content: z.string(),
  truncated: z.boolean(),
  original_bytes: count,
})

export type ExecutionSummary = z.infer<typeof executionSummarySchema>
export type ExecutionAttemptSummary = z.infer<typeof executionAttemptSchema>
export type AttemptRunSummary = z.infer<typeof attemptRunSummarySchema>
export type RunEventSummary = z.infer<typeof runEventSummarySchema>
export type RunEventsPage = z.infer<typeof runEventsPageSchema>
export type RunCallSummary = z.infer<typeof runCallSummarySchema>
export type RunCallsPage = z.infer<typeof runCallsPageSchema>
export type CheckpointMetadata = z.infer<typeof checkpointMetadataSchema>
export type EffectSummary = z.infer<typeof effectSummarySchema>
export type EffectsPage = z.infer<typeof effectsPageSchema>
export type EffectAccessSummary = z.infer<typeof effectAccessSchema>
export type EffectAccessesPage = z.infer<typeof effectAccessesPageSchema>
export type PreviewResponse = z.infer<typeof previewResponseSchema>

export type PreviewRequest = {
  resource_type: 'recording_event' | 'checkpoint' | 'effect'
  attempt_id?: string
  sequence?: string
  checkpoint_id?: string
  effect_id?: string
  field: string
}

type Caller = <T>(signal: AbortSignal | undefined, fn: (t: Transport) => Promise<T>) => Promise<T>

function safeSegment(id: string) {
  if (!id || id === '.' || id === '..') throw invalid()
  return encodeURIComponent(id)
}

export function executionEndpoints(call: Caller, taskPath: (id: string) => `/tasks/${string}`) {
  return {
    getExecution: (taskID: string, s?: AbortSignal) =>
      call(s, async (t) => {
        const res = (await getJSON(t, `${taskPath(taskID)}/execution`, executionSummarySchema)).data
        if (res.task.task_id !== taskID) throw invalid()
        return res
      }),

    getAttemptRun: (taskID: string, attemptID: string, headOnly = false, s?: AbortSignal) =>
      call(s, async (t) => {
        const q = headOnly ? '?head_only=true' : ''
        const res = (
          await getJSON(
            t,
            `${taskPath(taskID)}/attempts/${safeSegment(attemptID)}/run${q}`,
            attemptRunSummarySchema,
          )
        ).data
        if (res.attempt_id !== attemptID) throw invalid()
        return res
      }),

    listRunEvents: (
      taskID: string,
      attemptID: string,
      params: { throughSequence?: string; after?: string; limit?: number },
      s?: AbortSignal,
    ) =>
      call(s, async (t) => {
        const q = new URLSearchParams({ limit: String(params.limit ?? 20) })
        if (params.throughSequence) q.set('through_sequence', params.throughSequence)
        if (params.after) q.set('after', params.after)
        return (
          await getJSON(
            t,
            `${taskPath(taskID)}/attempts/${safeSegment(attemptID)}/run/events?${q}`,
            runEventsPageSchema,
          )
        ).data
      }),

    listRunCalls: (
      taskID: string,
      attemptID: string,
      params: {
        throughSequence?: string
        after?: string
        startSequence?: string
        limit?: number
      },
      s?: AbortSignal,
    ) =>
      call(s, async (t) => {
        const q = new URLSearchParams({ limit: String(params.limit ?? 20) })
        if (params.throughSequence) q.set('through_sequence', params.throughSequence)
        if (params.after) q.set('after', params.after)
        if (params.startSequence) q.set('start_sequence', params.startSequence)
        return (
          await getJSON(
            t,
            `${taskPath(taskID)}/attempts/${safeSegment(attemptID)}/run/calls?${q}`,
            runCallsPageSchema,
          )
        ).data
      }),

    listCheckpoints: (taskID: string, after = 0, limit = 20, s?: AbortSignal) =>
      call(s, async (t) =>
        (
          await getJSON(
            t,
            `${taskPath(taskID)}/checkpoints?after=${after}&limit=${limit}`,
            checkpointsPageSchema,
          )
        ).data.checkpoints,
      ),

    getCheckpoint: (taskID: string, checkpointID: string, s?: AbortSignal) =>
      call(s, async (t) => {
        const res = (
          await getJSON(
            t,
            `${taskPath(taskID)}/checkpoints/${safeSegment(checkpointID)}`,
            checkpointMetadataSchema,
          )
        ).data
        if (res.task_id !== taskID || res.checkpoint_id !== checkpointID) throw invalid()
        return res
      }),

    listEffects: (taskID: string, params: { cursor?: string; limit?: number }, s?: AbortSignal) =>
      call(s, async (t) => {
        const q = new URLSearchParams({ limit: String(params.limit ?? 20) })
        if (params.cursor) q.set('cursor', params.cursor)
        return (await getJSON(t, `${taskPath(taskID)}/effects?${q}`, effectsPageSchema)).data
      }),

    listEffectAccesses: (
      taskID: string,
      params: { effectID?: string; attemptID?: string; cursor?: string; limit?: number },
      s?: AbortSignal,
    ) =>
      call(s, async (t) => {
        const q = new URLSearchParams({ limit: String(params.limit ?? 20) })
        if (params.attemptID) q.set('attempt_id', params.attemptID)
        if (params.cursor) q.set('cursor', params.cursor)
        const suffix = params.effectID
          ? `/effects/${safeSegment(params.effectID)}/accesses`
          : '/effects/accesses'
        return (await getJSON(t, `${taskPath(taskID)}${suffix}?${q}`, effectAccessesPageSchema))
          .data
      }),

    previewExecution: (taskID: string, body: PreviewRequest, s?: AbortSignal) =>
      call(
        s,
        async (t) =>
          (
            await getJSON(t, `${taskPath(taskID)}/execution/preview`, previewResponseSchema, {
              post: true,
              body: JSON.stringify(body),
            })
          ).data,
      ),
  }
}
