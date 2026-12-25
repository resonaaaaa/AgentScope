import { useState, useEffect } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { ChevronRight, Copy } from 'lucide-react'
import { StatusBadge } from '@/components/common'
import { Alert, Button, Table, toast } from '@/components/ui'
import { APIError } from '@/api/errors'
import { formatTime } from '@/lib/format'
import type { TaskRow } from '@/api/tasks'
import './tasks.css'

export function Problem({
  error,
  retry,
  stale,
}: {
  error: unknown
  retry?: () => void
  stale?: boolean
}) {
  if (!error) return null
  const api = error instanceof APIError ? error : null
  return (
    <Alert>
      {stale ? 'Stale data · ' : ''}
      {api?.status === 404
        ? 'Task or resource not found or not visible to this Owner.'
        : (api?.message ?? 'Could not load this resource.')}{' '}
      {api?.requestID && <code>Request {api.requestID}</code>}{' '}
      {retry && (
        <Button variant="outline" onClick={retry}>
          Retry
        </Button>
      )}
    </Alert>
  )
}
export function Stamp({ at }: { at?: string }) {
  return at ? (
    <time title={at} dateTime={at}>
      {formatTime(new Date(at))}
    </time>
  ) : (
    <>—</>
  )
}
function Elapsed({ start }: { start: string }) {
  const [now, set] = useState(Date.now)
  useEffect(() => {
    const timer = setInterval(() => set(Date.now()), 1000)
    return () => clearInterval(timer)
  }, [])
  return <>Running · {Math.max(0, Math.floor((now - Date.parse(start)) / 1000))}s</>
}
export function Duration({
  value: t,
}: {
  value: { started_at?: string; finished_at?: string; status: string }
}) {
  if (!t.started_at) return <>{t.finished_at ? '—' : 'Not started'}</>
  if (!t.finished_at)
    return ['running', 'cancel_requested'].includes(t.status) ? (
      <Elapsed start={t.started_at} />
    ) : (
      <>—</>
    )
  return <>{((Date.parse(t.finished_at) - Date.parse(t.started_at)) / 1000).toFixed(2)}s</>
}
export function CopyID({ id }: { id: string }) {
  return (
    <Button
      variant="ghost"
      size="icon"
      aria-label="Copy task ID"
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(id)
          toast('Task ID copied')
        } catch {
          toast('Copy unavailable')
        }
      }}
    >
      <Copy />
    </Button>
  )
}
export function Rows({ items, back }: { items: TaskRow[]; back?: object }) {
  const navigate = useNavigate()
  return (
    <Table className="task-table">
      <thead>
        <tr>
          <th>Task ID</th>
          <th>Agent</th>
          <th>Status</th>
          <th>Attempts</th>
          <th>Created</th>
          <th>Duration</th>
          <th aria-label="Open" />
        </tr>
      </thead>
      <tbody>
        {items.map((t) => {
          const to = '/tasks/' + encodeURIComponent(t.task_id)
          return (
            <tr
              key={t.task_id}
              onClick={(e) => {
                if (!(e.target as Element).closest('a,button')) void navigate(to, { state: back })
              }}
            >
              <td>
                <div className="flex items-center">
                  <Link
                    title={t.task_id}
                    className="task-link font-mono truncate"
                    to={to}
                    state={back}
                  >
                    {t.task_id}
                  </Link>
                  <CopyID id={t.task_id} />
                </div>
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
                <Duration value={t} />
              </td>
              <td>
                <ChevronRight size={16} />
              </td>
            </tr>
          )
        })}
      </tbody>
    </Table>
  )
}
