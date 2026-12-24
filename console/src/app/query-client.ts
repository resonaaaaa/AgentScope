import { QueryClient } from '@tanstack/react-query'
import { APIError } from '@/api/errors'
export const resourceKey = (
  resource: string,
  session: number,
  params: Record<string, string | number> = {},
) => [resource, session, params] as const
export function createQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: {
        staleTime: 30000,
        gcTime: 300000,
        retry: (count, error) =>
          count < 1 &&
          error instanceof APIError &&
          (error.status >= 500 || error.code === 'network' || error.code === 'timeout'),
      },
      mutations: { retry: false },
    },
  })
}
