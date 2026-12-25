import { useQuery } from '@tanstack/react-query'
import { resourceKey } from '@/app/query-client'
import type { OwnerAPI, ListParams } from '@/api/tasks'
export const firstPage = { limit: 20, status: '', cursor: '' }
export function useTasks(api: OwnerAPI, session: number, params: ListParams = firstPage) {
  return useQuery({
    queryKey: resourceKey('tasks', session, params),
    queryFn: ({ signal }) => api.listTasks(params, signal),
    refetchInterval: params.cursor ? false : 30000,
  })
}
