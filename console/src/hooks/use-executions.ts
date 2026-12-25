import { useQuery } from '@tanstack/react-query'
import { resourceKey } from '@/app/query-client'
import type { OwnerAPI } from '@/api/tasks'

export function useExecutionSummary(api: OwnerAPI, session: number, taskID: string) {
  return useQuery({
    queryKey: resourceKey('execution', session, { taskID }),
    queryFn: ({ signal }) => api.getExecution(taskID, signal),
    gcTime: 0,
  })
}

export function useAttemptRun(
  api: OwnerAPI,
  session: number,
  taskID: string,
  attemptID: string | undefined,
  enabled: boolean,
) {
  return useQuery({
    queryKey: resourceKey('execution-run', session, { taskID, attemptID: attemptID ?? '' }),
    queryFn: ({ signal }) => api.getAttemptRun(taskID, attemptID!, false, signal),
    enabled: enabled && Boolean(attemptID),
    gcTime: 0,
  })
}

export function useAttemptRunHead(
  api: OwnerAPI,
  session: number,
  taskID: string,
  attemptID: string | undefined,
  active: boolean,
) {
  return useQuery({
    queryKey: resourceKey('execution-run-head', session, { taskID, attemptID: attemptID ?? '' }),
    queryFn: ({ signal }) => api.getAttemptRun(taskID, attemptID!, true, signal),
    enabled: active && Boolean(attemptID),
    refetchInterval: active ? 5000 : false,
    refetchIntervalInBackground: false,
    gcTime: 0,
  })
}

export function useRunCalls(
  api: OwnerAPI,
  session: number,
  taskID: string,
  attemptID: string | undefined,
  runID: string | undefined,
  throughSequence: string | undefined,
  after: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: resourceKey('execution-calls', session, {
      taskID,
      attemptID: attemptID ?? '',
      runID: runID ?? '',
      throughSequence: throughSequence ?? '',
      after,
    }),
    queryFn: ({ signal }) =>
      api.listRunCalls(taskID, attemptID!, { throughSequence, after, limit: 20 }, signal),
    enabled: enabled && Boolean(attemptID) && Boolean(runID) && Boolean(throughSequence),
    gcTime: 0,
  })
}

export function useRunEvents(
  api: OwnerAPI,
  session: number,
  taskID: string,
  attemptID: string | undefined,
  runID: string | undefined,
  throughSequence: string | undefined,
  after: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: resourceKey('execution-events', session, {
      taskID,
      attemptID: attemptID ?? '',
      runID: runID ?? '',
      throughSequence: throughSequence ?? '',
      after,
    }),
    queryFn: ({ signal }) =>
      api.listRunEvents(taskID, attemptID!, { throughSequence, after, limit: 20 }, signal),
    enabled: enabled && Boolean(attemptID) && Boolean(runID) && Boolean(throughSequence),
    gcTime: 0,
  })
}

export function useTaskCheckpoints(
  api: OwnerAPI,
  session: number,
  taskID: string,
  after: number,
  enabled: boolean,
) {
  return useQuery({
    queryKey: resourceKey('execution-checkpoints', session, { taskID, after }),
    queryFn: ({ signal }) => api.listCheckpoints(taskID, after, 20, signal),
    enabled,
    gcTime: 0,
  })
}

export function useCheckpointLookup(
  api: OwnerAPI,
  session: number,
  taskID: string,
  checkpointID: string | undefined,
) {
  return useQuery({
    queryKey: resourceKey('execution-checkpoint', session, {
      taskID,
      checkpointID: checkpointID ?? '',
    }),
    queryFn: ({ signal }) => api.getCheckpoint(taskID, checkpointID!, signal),
    enabled: Boolean(checkpointID),
    retry: false,
    gcTime: 0,
  })
}

export function useTaskEffects(
  api: OwnerAPI,
  session: number,
  taskID: string,
  cursor: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: resourceKey('execution-effects', session, { taskID, cursor }),
    queryFn: ({ signal }) => api.listEffects(taskID, { cursor, limit: 20 }, signal),
    enabled,
    gcTime: 0,
  })
}

export function useEffectAccesses(
  api: OwnerAPI,
  session: number,
  taskID: string,
  effectID: string | undefined,
  attemptID: string | undefined,
  cursor: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: resourceKey('execution-effect-accesses', session, {
      taskID,
      effectID: effectID ?? '',
      attemptID: attemptID ?? '',
      cursor,
    }),
    queryFn: ({ signal }) =>
      api.listEffectAccesses(taskID, { effectID, attemptID, cursor, limit: 20 }, signal),
    enabled,
    gcTime: 0,
  })
}
