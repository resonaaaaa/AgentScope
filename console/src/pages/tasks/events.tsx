import { useLocale } from '@/i18n'
import { useEffect, useRef, useState } from 'react'
import { useQueryClient, useQuery } from '@tanstack/react-query'
import { Button, Card } from '@/components/ui'
import { resourceKey } from '@/app/query-client'
import { terminal, type Task, type TaskEvent } from '@/api/tasks'
import { subscribe } from '@/api/task-events'
import type { Session } from './index'
import { Stamp, Problem } from './shared'
export function Events({ api, id, session }: Session & { id: string }) {
  const { tr, label, locale } = useLocale()
  const cache = useQueryClient()
  const [state, set] = useState<{ value: string; error?: unknown }>({ value: 'Reading history' })
  const [items, show] = useState<TaskEvent[]>([])
  const [after, page] = useState<number | null>(null)
  const history = useQuery({
    queryKey: resourceKey('events', session, { taskID: id, after: after ?? 0 }),
    enabled: after !== null,
    gcTime: 0,
    queryFn: ({ signal }) => api.events(id, after ?? 0, signal),
  })
  const retry = useRef<() => void>(undefined)
  useEffect(() => {
    const key = (resource: string) => resourceKey(resource, session, { taskID: id })
    const stream = subscribe(api, id, {
      items: show,
      status: (value, error) => set({ value, error }),
      refresh: async () => {
        void cache.invalidateQueries({ queryKey: ['tasks', session] })
        await Promise.all(
          ['task', 'attempts'].map((name) =>
            cache.refetchQueries({ queryKey: key(name), type: 'active' }, { throwOnError: true }),
          ),
        )
        const t = cache.getQueryData<Task>(key('task'))
        return !!t && terminal(t.status)
      },
    })
    retry.current = stream.restart
    return () => stream.close()
  }, [api, id, cache, session])
  const rows = after === null ? items : (history.data ?? [])
  return (
    <Card>
      <div className="task-bar !px-0 !pt-0">
        <h2>{tr('Events')}</h2>
        <div className="cluster">
          <p aria-live="polite">
            {locale === 'zh-CN' && state.value === 'Live' ? tr('Streaming') : label(state.value)}
          </p>
          {state.value !== 'Settled' && (
            <Button variant="outline" onClick={() => retry.current?.()}>
              {tr('Reconnect')}
            </Button>
          )}
        </div>
      </div>
      <Problem error={state.error} retry={() => retry.current?.()} />
      {(items[0]?.sequence ?? 0) > 1 && (
        <div className="cluster">
          <Button
            variant="outline"
            disabled={after === 0}
            onClick={() => page(Math.max(0, (after ?? items[0]!.sequence - 1) - 100))}
          >
            {tr('Earlier events')}
          </Button>
          <Button variant="outline" disabled={after === null} onClick={() => page(null)}>
            {tr('Latest')}
          </Button>
        </div>
      )}
      {after !== null && <Problem error={history.error} retry={() => void history.refetch()} />}
      <ol className="max-h-80 overflow-auto">
        {rows.map((e) => (
          <li className="task-event" key={e.event_id}>
            <code>#{e.sequence}</code>
            <strong>{label(e.event_type)}</strong>
            <Stamp at={e.created_at} />
          </li>
        ))}
      </ol>
    </Card>
  )
}
