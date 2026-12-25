import { useLocale } from '@/i18n'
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
  const { tr, label } = useLocale()
  if (!error) return null
  const api = error instanceof APIError ? error : null
  return (
    <Alert>
      {stale ? tr('Stale data · ') : ''}
      {api?.status === 404
        ? tr('Task or resource not found or not visible to this Owner.')
        : api
          ? label(api.message)
          : tr('Could not load this resource.')}{' '}
      {api?.requestID && (
        <code>
          {tr('Request')} {api.requestID}
        </code>
      )}{' '}
      {retry && (
        <Button variant="outline" onClick={retry}>
          {tr('Retry')}
        </Button>
      )}
    </Alert>
  )
}
export function Stamp({ at }: { at?: string }) {
  const { locale } = useLocale()
  return at ? (
    <time title={at} dateTime={at}>
      {formatTime(new Date(at), locale)}
    </time>
  ) : (
    <>—</>
  )
}
function Elapsed({ start }: { start: string }) {
  const { tr } = useLocale()
  const [now, set] = useState(Date.now)
  useEffect(() => {
    const timer = setInterval(() => set(Date.now()), 1000)
    return () => clearInterval(timer)
  }, [])
  return (
    <>
      {tr('Running ·')} {Math.max(0, Math.floor((now - Date.parse(start)) / 1000))}
      {tr('s')}
    </>
  )
}
export function Duration({
  value: t,
}: {
  value: { started_at?: string; finished_at?: string; status: string }
}) {
  const { tr } = useLocale()
  if (!t.started_at) return <>{t.finished_at ? '—' : tr('Not started')}</>
  if (!t.finished_at)
    return ['running', 'cancel_requested'].includes(t.status) ? (
      <Elapsed start={t.started_at} />
    ) : (
      <>—</>
    )
  return (
    <>
      {((Date.parse(t.finished_at) - Date.parse(t.started_at)) / 1000).toFixed(2)}
      {tr('s')}
    </>
  )
}
export function CopyID({ id }: { id: string }) {
  const { tr } = useLocale()
  return (
    <Button
      variant="ghost"
      size="icon"
      aria-label={tr('Copy task ID')}
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(id)
          toast(tr('Task ID copied'))
        } catch {
          toast(tr('Copy unavailable'))
        }
      }}
    >
      <Copy />
    </Button>
  )
}
export function Rows({ items, back }: { items: TaskRow[]; back?: object }) {
  const { tr } = useLocale()
  const navigate = useNavigate()
  return (
    <Table className="task-table">
      <thead>
        <tr>
          <th>{tr('Task ID')}</th>
          <th>{tr('Agent')}</th>
          <th>{tr('Status')}</th>
          <th>{tr('Attempt count')}</th>
          <th>{tr('Created')}</th>
          <th>{tr('Duration')}</th>
          <th aria-label={tr('Open')} />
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
