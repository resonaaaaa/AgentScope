import { useQuery } from '@tanstack/react-query'
import type { AdminAPI, HistoryPageParams, WorkerListParams } from '@/api/workers'

export const defaultWorkerListParams: WorkerListParams = {
  status: '',
  agentType: '',
  limit: 20,
  cursor: '',
}

export function adminQueryKey(
  resource: string,
  session: number,
  params: Record<string, string | number> = {},
) {
  return [`admin:${resource}`, session, params] as const
}

export function useWorkerSummary(api: AdminAPI, session: number) {
  return useQuery({
    queryKey: adminQueryKey('worker-summary', session),
    queryFn: ({ signal }) => api.summary(signal),
    refetchInterval: 15000,
    refetchIntervalInBackground: false,
    refetchOnWindowFocus: true,
  })
}

export function useWorkerList(api: AdminAPI, session: number, params: WorkerListParams) {
  return useQuery({
    queryKey: adminQueryKey('workers', session, params),
    queryFn: ({ signal }) => api.listWorkers(params, signal),
    refetchInterval: params.cursor ? false : 15000,
    refetchIntervalInBackground: false,
    refetchOnWindowFocus: true,
    placeholderData: (prev) => prev,
  })
}

export function useWorkerDetail(
  api: AdminAPI,
  session: number,
  workerID: string,
  observingDrain = false,
) {
  return useQuery({
    queryKey: adminQueryKey('worker-detail', session, { workerID }),
    queryFn: ({ signal }) => api.getWorker(workerID, signal),
    refetchInterval: observingDrain ? 5000 : 10000,
    refetchIntervalInBackground: false,
    refetchOnWindowFocus: true,
  })
}

export function useWorkerAttempts(
  api: AdminAPI,
  session: number,
  workerID: string,
  params: HistoryPageParams,
  enabled: boolean,
) {
  return useQuery({
    queryKey: adminQueryKey('worker-attempts', session, { workerID, ...params }),
    queryFn: ({ signal }) => api.listAttempts(workerID, params, signal),
    enabled,
    placeholderData: (prev) => prev,
  })
}

export function useWorkerHeartbeats(
  api: AdminAPI,
  session: number,
  workerID: string,
  params: HistoryPageParams,
  enabled: boolean,
) {
  return useQuery({
    queryKey: adminQueryKey('worker-heartbeats', session, { workerID, ...params }),
    queryFn: ({ signal }) => api.listHeartbeats(workerID, params, signal),
    enabled,
    placeholderData: (prev) => prev,
  })
}
