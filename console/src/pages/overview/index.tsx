import { useLocale } from '@/i18n'
import { ArrowRight, Globe2, Activity, ShieldCheck, RefreshCw } from 'lucide-react'
import { Link } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { useConnection } from '@/app/connection'
import { effectiveTarget } from '@/app/connection/address'
import { resourceKey } from '@/app/query-client'
import { PageHeader, StatusBadge } from '@/components/common'
import { LoadingState, EmptyState } from '@/components/feedback'
import { Button, Card } from '@/components/ui'
import { health } from '@/api/health'
import { APIError } from '@/api/errors'
import { statuses, type OwnerAPI, type TaskRow } from '@/api/tasks'
import { useTasks } from '@/hooks/use-tasks'
import { Rows, Stamp, Problem } from '../tasks/shared'
import { RuntimeArt } from './runtime-art'
import './overview.css'

function Probe({ kind }: { kind: 'live' | 'ready' }) {
  const { tr, label } = useLocale()
  const { session, origin } = useConnection()
  const q = useQuery({
    queryKey: resourceKey('health', session, { kind, origin }),
    queryFn: ({ signal }) => health(origin, kind, signal),
    refetchInterval: 30000,
  })
  const Icon = kind === 'live' ? Activity : ShieldCheck
  const failed = q.error instanceof APIError && q.error.status === 503
  return (
    <div className="probe">
      <Icon size={19} />
      <div>
        <h3>{kind === 'live' ? tr('Live') : tr('Ready')}</h3>
        <p>
          {q.error
            ? failed
              ? tr('Service unavailable · 503')
              : tr('Cannot verify')
            : q.isPending
              ? tr('Checking…')
              : tr('Healthy')}
        </p>
        {q.error && !failed && <p>{label(q.error.message)}</p>}
        {q.data && (
          <small>
            {q.error ? tr('Stale · last healthy') : tr('Checked')}{' '}
            <Stamp at={new Date(q.data).toISOString()} />
          </small>
        )}
        {q.error && (
          <small>
            {tr('Failed')} <Stamp at={new Date(q.errorUpdatedAt).toISOString()} />
          </small>
        )}
      </div>
      <Button
        variant="ghost"
        size="icon"
        aria-label={kind === 'live' ? tr('Check live') : tr('Check ready')}
        busy={q.isFetching}
        onClick={() => void q.refetch()}
      >
        <RefreshCw />
      </Button>
    </div>
  )
}
export function Distribution({ rows }: { rows: TaskRow[] }) {
  const { label } = useLocale()
  const counts = statuses.map((status) => ({
    status,
    count: rows.filter((r) => r.status === status).length,
  }))
  const unknown = rows.filter((r) => !statuses.includes(r.status)).length
  if (unknown) counts.push({ status: 'other', count: unknown })
  return (
    <div className="sample">
      <div className="segments" aria-hidden>
        {counts.map(
          ({ status, count }) =>
            count > 0 && <span key={status} data-state={status} style={{ flex: count }} />,
        )}
      </div>
      <ul>
        {counts.map(({ status, count }) => (
          <li key={status}>
            <i data-state={status} />
            {label(status)}
            <strong>{count}</strong>
          </li>
        ))}
      </ul>
    </div>
  )
}
function Recent({ api, session }: { api: OwnerAPI; session: number }) {
  const { tr } = useLocale()
  const query = useTasks(api, session)
  const rows = query.data?.tasks
  return (
    <Card className="section task-panel">
      <div className="task-bar">
        <div>
          <h2>{tr('Recent tasks')}</h2>
          <p>{tr('Latest 20 by creation time · this Owner only')}</p>
        </div>
        <Link className="button outline-btn" to="/tasks">
          {tr('All tasks')} <ArrowRight />
        </Link>
      </div>
      <Problem stale={!!rows} error={query.error} retry={() => void query.refetch()} />
      {query.isPending && <LoadingState />}
      {rows && (
        <>
          <div className="task-bar !py-0">
            <strong>
              {tr('Sample size ·')} {rows.length}
            </strong>
            <p>
              {tr('Updated')} <Stamp at={new Date(query.dataUpdatedAt).toISOString()} />
            </p>
          </div>
          <Distribution rows={rows} />
          {rows.length ? (
            <Rows items={rows} />
          ) : (
            <EmptyState
              title={tr('No tasks yet')}
              description={tr('Open Tasks to create your first task.')}
            />
          )}
        </>
      )}
    </Card>
  )
}
export function Component() {
  const { tr } = useLocale()
  const c = useConnection()
  return (
    <>
      <PageHeader title={tr('Overview')} description={tr('Your AgentScope runtime at a glance.')} />
      <Card className="hero">
        <RuntimeArt />
        <div className="hero-copy">
          <div className="cluster">
            <h2>{tr('Runtime connection')}</h2>
            <StatusBadge status={c.status} />
          </div>
          <p className="endpoint">
            <Globe2 size={15} />
            <code>{effectiveTarget(c)}</code>
          </p>
          <div className="cluster">
            <Link className="button primary" to="/settings">
              {c.api ? tr('Manage connection') : tr('Configure connection')}
              <ArrowRight />
            </Link>
            {c.verifiedAt && (
              <small>
                {tr('Verified')} <Stamp at={c.verifiedAt.toISOString()} />
              </small>
            )}
          </div>
        </div>
      </Card>
      <Card className="probes">
        <Probe kind="live" />
        <Probe kind="ready" />
      </Card>
      {c.api ? (
        <Recent api={c.api} session={c.session} />
      ) : (
        <Card className="section">
          <EmptyState
            title={tr('Connect a runtime')}
            description={tr(
              'Verify your Owner token in Settings to see recent tasks. Health checks are anonymous.',
            )}
          />
        </Card>
      )}
      <details className="coverage">
        <summary>{tr('Monitoring coverage')}</summary>
        <p>
          {tr(
            'Live checks the process. Ready checks its dependencies together. For MySQL or Dispatcher failures, check the Runtime logs. Individual component health, worker inventory, totals, trends and activity across tasks are unavailable.',
          )}
        </p>
      </details>
    </>
  )
}
