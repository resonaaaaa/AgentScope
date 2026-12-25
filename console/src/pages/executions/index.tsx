import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { ChevronRight, RefreshCw, Workflow } from 'lucide-react'
import { useLocale } from '@/i18n'
import { useConnection } from '@/app/connection'
import { firstPage, useTasks } from '@/hooks/use-tasks'
import { PageHeader, StatusBadge } from '@/components/common'
import { Button, Card, Input, Table } from '@/components/ui'
import { EmptyState, LoadingState } from '@/components/feedback'
import { Problem, Stamp } from '@/pages/tasks/shared'
import { ExecutionExplorer } from './explorer'
import './executions.css'

export function Component() {
  const { tr } = useLocale()
  const { taskID, attemptID } = useParams()
  const { api, session } = useConnection()

  if (!api) {
    return (
      <>
        <PageHeader
          title={tr('Executions')}
          description={tr('Explore task execution history, runs, checkpoints and effects.')}
        />
        <Card>
          <EmptyState
            icon={Workflow}
            title={tr('Connect a runtime')}
            description={tr('Verify Owner access to explore executions.')}
          >
            <Link to="/settings" className="button primary">
              {tr('Open settings')}
            </Link>
          </EmptyState>
        </Card>
      </>
    )
  }

  if (taskID) {
    return (
      <ExecutionExplorer
        key={`${session}:${taskID}`}
        api={api}
        session={session}
        taskID={taskID}
        attemptIDFromRoute={attemptID}
      />
    )
  }

  return <ExecutionsLanding api={api} session={session} />
}

function ExecutionsLanding({
  api,
  session,
}: {
  api: NonNullable<ReturnType<typeof useConnection>['api']>
  session: number
}) {
  const { tr } = useLocale()
  const navigate = useNavigate()
  const [jumpID, setJumpID] = useState('')
  const [cursor, setCursor] = useState('')
  const [stack, setStack] = useState<string[]>([])

  const query = useTasks(api, session, { ...firstPage, cursor })
  const rows = query.data?.tasks

  return (
    <>
      <PageHeader
        title={tr('Executions')}
        description={tr('Explore task execution history, runs, checkpoints and effects.')}
        action={
          <Button
            variant="outline"
            type="button"
            busy={query.isFetching}
            onClick={() => void query.refetch()}
          >
            <RefreshCw />
            {tr('Refresh')}
          </Button>
        }
      />

      <Card className="worker-panel">
        <form
          className="exec-jump-form"
          onSubmit={(e) => {
            e.preventDefault()
            const id = jumpID.trim()
            if (!id) return
            void navigate(`/executions/${encodeURIComponent(id)}`)
          }}
        >
          <label>
            {tr('Jump to Task ID')}
            <Input
              aria-label={tr('Jump to Task ID')}
              placeholder={tr('Enter exact Task ID')}
              value={jumpID}
              onChange={(e) => setJumpID(e.target.value)}
            />
          </label>
          <Button type="submit" disabled={!jumpID.trim()}>
            {tr('Open execution')}
          </Button>
        </form>

        <Problem error={query.error} stale={Boolean(rows)} retry={() => void query.refetch()} />
        {query.isPending && <LoadingState />}
        {rows &&
          (rows.length === 0 ? (
            <EmptyState
              icon={Workflow}
              title={tr('No tasks yet')}
              description={tr('Explore task execution history, runs, checkpoints and effects.')}
            />
          ) : (
            <>
              <Table>
                <thead>
                  <tr>
                    <th>{tr('Task ID')}</th>
                    <th>{tr('Agent')}</th>
                    <th>{tr('Status')}</th>
                    <th>{tr('Attempt count')}</th>
                    <th>{tr('Created')}</th>
                    <th aria-label={tr('Open')} />
                  </tr>
                </thead>
                <tbody>
                  {rows.map((t) => {
                    const to = `/executions/${encodeURIComponent(t.task_id)}`
                    return (
                      <tr
                        key={t.task_id}
                        onClick={(e) => {
                          if (!(e.target as Element).closest('a,button')) void navigate(to)
                        }}
                      >
                        <td className="font-mono">
                          <Link to={to} className="task-link">
                            {t.task_id}
                          </Link>
                        </td>
                        <td>
                          {t.agent_type} <small>v{t.agent_version}</small>
                        </td>
                        <td>
                          <StatusBadge status={t.status} />
                        </td>
                        <td>{t.attempt_count}</td>
                        <td>
                          <Stamp at={t.created_at} />
                        </td>
                        <td>
                          <ChevronRight size={16} />
                        </td>
                      </tr>
                    )
                  })}
                </tbody>
              </Table>
              {(stack.length > 0 || query.data?.next_cursor) && (
                <div className="exec-pager">
                  <Button
                    variant="outline"
                    type="button"
                    disabled={stack.length === 0}
                    onClick={() => {
                      const prev = stack[stack.length - 1] ?? ''
                      setStack((s) => s.slice(0, -1))
                      setCursor(prev)
                    }}
                  >
                    {tr('Previous page')}
                  </Button>
                  <Button
                    variant="outline"
                    type="button"
                    disabled={!query.data?.next_cursor}
                    onClick={() => {
                      const next = query.data?.next_cursor
                      if (next) {
                        setStack((s) => [...s, cursor])
                        setCursor(next)
                      }
                    }}
                  >
                    {tr('Next page')}
                  </Button>
                </div>
              )}
            </>
          ))}
      </Card>
    </>
  )
}
