import { useLocale } from '@/i18n'
import { Events } from './events'
import { Cancel } from './commands'
import { useEffect, useMemo } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link, useLocation } from 'react-router-dom'
import { ArrowLeft, RefreshCw } from 'lucide-react'
import { PageHeader, StatusBadge } from '@/components/common'
import { LoadingState } from '@/components/feedback'
import { Button, Card } from '@/components/ui'
import { resourceKey } from '@/app/query-client'
import { inspectJSON } from '@/api/json'
import { APIError } from '@/api/errors'
import type { Session } from './index'
import type { Task } from '@/api/tasks'
import { newest } from './filters'
import { Stamp, Duration, CopyID, Problem } from './shared'

export function Payload({
  title,
  text,
  open = false,
}: {
  title: string
  text: string
  open?: boolean
}) {
  const view = useMemo(() => inspectJSON(text, true).display, [text])
  return (
    <details open={open} className="payload">
      <summary>
        {title}
        <span>
          {view.slice(0, 90)}
          {view.length > 90 ? '…' : ''}
        </span>
      </summary>
      <pre>{view}</pre>
    </details>
  )
}
type Props = Session & { id: string }
export function Detail({ api, session, id }: Props) {
  const { tr } = useLocale()
  const { state } = useLocation()
  const back = state?.session === session ? state : null
  const options = (name: string) => ({
    queryKey: resourceKey(name, session, { taskID: id }),
    gcTime: 0,
  })
  const task = useQuery({
    ...options('task'),
    queryFn: ({ signal }) => api.getTask(id, signal),
    structuralSharing: (a, b) => newest(a as Task | undefined, b as Task),
  })

  const t = task.data
  const attempts = useQuery({
    ...options('attempts'),
    enabled: !!t,
    queryFn: ({ signal }) => api.attempts(id, signal),
  })
  const result = useQuery({
    ...options('result'),
    enabled: t?.status === 'succeeded',
    queryFn: ({ signal }) => api.result(id, signal),
  })
  const refresh = task.refetch
  useEffect(() => {
    if (result.error instanceof APIError && result.error.status === 404) void refresh()
  }, [result.error, refresh])
  function reload() {
    void refresh()
    if (t) {
      void attempts.refetch()

      if (t.status === 'succeeded') void result.refetch()
    }
  }
  return (
    <>
      <Link
        className="cluster task-link mb-4"
        to={{ pathname: '/tasks', search: back?.search }}
        state={back}
      >
        <ArrowLeft size={15} />
        {tr('Back to Tasks')}
      </Link>
      <PageHeader
        title={tr('Task details')}
        description={id}
        action={
          <div className="cluster">
            <CopyID id={id} />
            <Link
              to={`/executions/${encodeURIComponent(id)}`}
              className="button outline-btn"
            >
              {tr('Open in Execution Explorer')}
            </Link>
            {t && <Cancel task={t} api={api} session={session} reload={reload} />}
            <Button variant="outline" busy={task.isFetching} onClick={reload}>
              <RefreshCw />
              {tr('Refresh')}
            </Button>
          </div>
        }
      />
      <Problem error={task.error} retry={reload} stale={!!t} />
      {task.isPending && <LoadingState />}
      {t && (
        <div className="task-sections">
          <Card>
            <div className="cluster">
              <h2>
                {t.agent_type} · v{t.agent_version}
              </h2>
              <StatusBadge status={t.status} />
            </div>
            <dl className="task-facts">
              <div>
                <dt>{tr('Created')}</dt>
                <dd>
                  <Stamp at={t.created_at} />
                </dd>
              </div>
              <div>
                <dt>{tr('Started')}</dt>
                <dd>
                  <Stamp at={t.started_at} />
                </dd>
              </div>
              <div>
                <dt>{tr('Finished')}</dt>
                <dd>
                  <Stamp at={t.finished_at} />
                </dd>
              </div>
              <div>
                <dt>{tr('Duration')}</dt>
                <dd>
                  <Duration value={t} />
                </dd>
              </div>
              <div>
                <dt>{tr('Schema')}</dt>
                <dd>{t.schema_version}</dd>
              </div>
              <div>
                <dt>{tr('Priority')}</dt>
                <dd>{t.execution_policy.priority}</dd>
              </div>
              <div>
                <dt>{tr('Attempt limit')}</dt>
                <dd>{t.execution_policy.max_attempts}</dd>
              </div>
              <div>
                <dt>{tr('Timeout')}</dt>
                <dd>
                  {t.execution_policy.timeout_seconds}
                  {tr('s')}
                </dd>
              </div>
              {t.execution_policy.deadline_at && (
                <div>
                  <dt>{tr('Deadline')}</dt>
                  <dd>
                    <Stamp at={t.execution_policy.deadline_at} />
                  </dd>
                </div>
              )}
            </dl>
          </Card>
          <Card>
            <h2>{tr('Attempts')}</h2>
            <Problem
              error={attempts.error}
              stale={!!attempts.data}
              retry={() => void attempts.refetch()}
            />
            {attempts.isPending && <LoadingState />}
            {attempts.data?.length === 0 && <p>{tr('Waiting for a worker to claim this task.')}</p>}
            {attempts.data?.map((a) => (
              <article key={a.attempt_id}>
                <div className="cluster">
                  <strong>{tr('Attempt {number}', { number: a.attempt_number })}</strong>
                  <StatusBadge status={a.status} />
                  <code>{a.worker_id}</code>
                  <Duration value={a} />
                  <Link
                    to={`/executions/${encodeURIComponent(id)}/attempts/${encodeURIComponent(a.attempt_id)}`}
                    className="button ghost"
                  >
                    {tr('Open in Execution Explorer')}
                  </Link>
                </div>
                <p>
                  <Stamp at={a.started_at} /> → <Stamp at={a.finished_at} />
                </p>
                <small>
                  {tr('Attempt ID')} {a.attempt_id}
                </small>
                {a.run_id && (
                  <p>
                    <Link className="task-link" to={'/executions/' + encodeURIComponent(a.run_id)}>
                      {tr('Run')} {a.run_id}
                    </Link>{' '}
                    {tr('· Details planned for M5.4')}
                  </p>
                )}
                {a.resume_checkpoint_id && (
                  <p>
                    {tr('Resumed from')} {a.resume_checkpoint_id}
                  </p>
                )}
                {a.error_code && (
                  <p>
                    {tr('Error ·')} {a.error_code}
                  </p>
                )}
              </article>
            ))}
          </Card>
          <Events api={api} id={id} session={session} />
          <Card>
            <h2>{tr('Input & Config')}</h2>
            <Payload title={tr('Input')} text={t.input} />
            <Payload title={tr('Config')} text={t.config} />
          </Card>
          <Card>
            <h2>{tr('Result')}</h2>
            {t.status === 'succeeded' ? (
              <>
                <Problem error={result.error} retry={() => void result.refetch()} />
                {result.data ? (
                  <Payload title={tr('Returned JSON')} text={result.data.result} open />
                ) : (
                  result.isPending && <LoadingState />
                )}
              </>
            ) : (
              <p>
                {t.status === 'failed'
                  ? tr('Task failed · ') + (t.error_code ?? tr('See attempts'))
                  : t.status === 'cancelled'
                    ? tr('Task cancelled. No result.')
                    : tr('No result available.')}
              </p>
            )}
          </Card>
        </div>
      )}
    </>
  )
}
