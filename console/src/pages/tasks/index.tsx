import { useLocale } from '@/i18n'
import { Create } from './commands'
import { Link, useLocation, useParams, useSearchParams } from 'react-router-dom'
import { RefreshCw, ListFilter } from 'lucide-react'
import { PageHeader } from '@/components/common'
import { Button, Card, Input, Select } from '@/components/ui'
import { LoadingState, EmptyState } from '@/components/feedback'
import { useConnection } from '@/app/connection'
import { useTasks } from '@/hooks/use-tasks'
import { statuses, type OwnerAPI } from '@/api/tasks'
import { filters, matches } from './filters'
import { Rows, Problem, Stamp } from './shared'
import { Detail } from './detail'

export type Session = { api: OwnerAPI; session: number }
export function Component() {
  const { tr } = useLocale()
  const { taskID } = useParams()
  const { api, session } = useConnection()
  if (!api)
    return (
      <>
        <PageHeader
          title={tr('Tasks')}
          description={tr('Manage task execution and inspect attempts.')}
        />
        <Card>
          <EmptyState
            title={tr('Connect a runtime')}
            description={tr('Verify Owner access to load tasks.')}
          >
            <Link to="/settings" className="button primary">
              {tr('Open settings')}
            </Link>
          </EmptyState>
        </Card>
      </>
    )
  return taskID ? (
    <Detail key={session + ':' + taskID} id={taskID} api={api} session={session} />
  ) : (
    <List key={session} api={api} session={session} />
  )
}
function List({ api, session }: Session) {
  const { tr, label } = useLocale()
  const [q, set] = useSearchParams()
  const { state } = useLocation()
  const stack: string[] = state?.session === session ? (state.stack ?? []) : []
  const params = filters(q)
  const query = useTasks(api, session, params)
  const rows = query.data?.tasks
  const items = matches(rows ?? [], q)
  function change(key: string, value: string, next = stack) {
    const copy = new URLSearchParams(q)
    if (value) copy.set(key, value)
    else copy.delete(key)
    const reset = ['limit', 'status'].includes(key)
    if (reset) copy.delete('cursor')
    set(copy, { state: { session, stack: reset ? [] : next }, replace: key !== 'cursor' })
  }
  const back = { session, search: q.toString(), stack }
  return (
    <>
      <PageHeader
        title={tr('Tasks')}
        description={tr('Manage task execution and inspect attempts.')}
        action={
          <div className="cluster">
            <Button variant="outline" busy={query.isFetching} onClick={() => void query.refetch()}>
              <RefreshCw />
              {tr('Refresh')}
            </Button>
            <Create api={api} session={session} back={back} />
          </div>
        }
      />
      <Card className="task-panel">
        <div className="task-tools">
          <label>
            {tr('Status')}
            <Select
              aria-label={tr('Status')}
              value={params.status}
              onChange={(e) => change('status', e.target.value)}
            >
              <option value="">{tr('All statuses')}</option>
              {statuses.map((v) => (
                <option key={v} value={v}>
                  {label(v)}
                </option>
              ))}
            </Select>
          </label>
          <label>
            {tr('Page size')}
            <Select
              aria-label={tr('Page size')}
              value={params.limit}
              onChange={(e) => change('limit', e.target.value)}
            >
              {[10, 20, 50, 100].map((v) => (
                <option key={v}>{v}</option>
              ))}
            </Select>
          </label>
          <Button variant="ghost" onClick={() => set({}, { state: null })}>
            {tr('Reset filters')}
          </Button>
        </div>
        <details className="filters" open={['agent', 'from', 'to', 'sort'].some((k) => q.has(k))}>
          <summary>
            <ListFilter size={16} /> {tr('Filter and sort this page')}
          </summary>
          <div className="task-tools">
            <label>
              {tr('Agent type')}
              <Input
                placeholder={tr('Exact match')}
                value={q.get('agent') ?? ''}
                onChange={(e) => change('agent', e.target.value)}
              />
            </label>
            {['from', 'to'].map((k) => (
              <label key={k}>
                {k === 'from' ? tr('Created from') : tr('Before')}
                <Input
                  type="datetime-local"
                  value={q.get(k) ?? ''}
                  onChange={(e) => change(k, e.target.value)}
                />
              </label>
            ))}
            <label>
              {tr('Sort this page')}
              <Select value={q.get('sort') ?? ''} onChange={(e) => change('sort', e.target.value)}>
                <option value="">{tr('Newest first')}</option>
                <option value="oldest">{tr('Oldest first')}</option>
                <option value="attempts">{tr('Most attempts')}</option>
              </Select>
            </label>
          </div>
        </details>
        <Problem error={query.error} stale={!!rows} retry={() => void query.refetch()} />
        {query.isPending && <LoadingState />}
        {rows && (
          <>
            <div className="task-bar">
              <p>
                {tr('Matched on this page')}{' '}
                <strong>
                  {items.length} / {rows.length}
                </strong>
              </p>
              <small>
                {tr('Updated')} <Stamp at={new Date(query.dataUpdatedAt).toISOString()} />
              </small>
            </div>
            {items.length ? (
              <Rows items={items} back={back} />
            ) : (
              <EmptyState
                title={
                  !rows.length && !params.status && !params.cursor
                    ? tr('No tasks yet')
                    : tr('No matching tasks on this page')
                }
                description={
                  rows.length
                    ? tr('Adjust local filters or move to another page.')
                    : tr('Create a task or reset filters to see more.')
                }
              />
            )}
          </>
        )}
        <div className="task-bar">
          <Button
            variant="outline"
            disabled={!params.cursor}
            onClick={() => change('cursor', stack.at(-1) ?? '', stack.slice(0, -1))}
          >
            {params.cursor && !stack.length ? tr('First page') : tr('Previous')}
          </Button>
          <Button
            variant="outline"
            disabled={!query.data?.next_cursor}
            onClick={() => change('cursor', query.data!.next_cursor!, [...stack, params.cursor])}
          >
            {tr('Next')}
          </Button>
        </div>
      </Card>
    </>
  )
}
