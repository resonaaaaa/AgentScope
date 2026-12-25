import { useQuery } from '@tanstack/react-query'
import type { AdminAPI } from '@/api/workers'
import type { MetricsGroup, MetricsWindow } from '@/api/observability'
import { adminQueryKey } from './use-workers'

export function useObservabilityHealth(
  api: AdminAPI | undefined,
  session: number,
  enabled: boolean,
  paused: boolean,
) {
  return useQuery({
    queryKey: adminQueryKey('observability-health', session),
    queryFn: ({ signal }) => api!.observabilityHealth(signal),
    enabled: Boolean(api) && enabled,
    refetchInterval: paused ? false : 10000,
    refetchIntervalInBackground: false,
    refetchOnWindowFocus: !paused,
  })
}

export function useObservabilitySnapshot(
  api: AdminAPI | undefined,
  session: number,
  enabled: boolean,
  paused: boolean,
) {
  return useQuery({
    queryKey: adminQueryKey('observability-snapshot', session),
    queryFn: ({ signal }) => api!.observabilitySnapshot(signal),
    enabled: Boolean(api) && enabled,
    refetchInterval: paused ? false : 10000,
    refetchIntervalInBackground: false,
    refetchOnWindowFocus: !paused,
  })
}

export function useObservabilityMetrics(
  api: AdminAPI | undefined,
  session: number,
  group: MetricsGroup,
  window: MetricsWindow,
  enabled: boolean,
  paused: boolean,
) {
  return useQuery({
    queryKey: adminQueryKey('observability-metrics', session, { group, window }),
    queryFn: ({ signal }) => api!.observabilityMetrics(group, window, signal),
    enabled: Boolean(api) && enabled,
    refetchInterval: paused ? false : 15000,
    refetchIntervalInBackground: false,
    refetchOnWindowFocus: !paused,
  })
}
