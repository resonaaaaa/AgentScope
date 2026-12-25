import { useState } from 'react'
import { Link, useLocation, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { ChevronRight, RefreshCw, Server } from 'lucide-react'
import { useLocale } from '@/i18n'
import { useAdminConnection } from '@/app/connection'
import { useWorkerList, useWorkerSummary } from '@/hooks/use-workers'
import { workerStatuses, type AdminAPI, type WorkerListParams } from '@/api/workers'
import { PageHeader, StatusBadge } from '@/components/common'
import { Alert, Button, Card, Input, Select, Table } from '@/components/ui'
import { EmptyState, LoadingState } from '@/components/feedback'
import { AdminConnectCard } from './connect'
import { AdminProblem, CapabilityList, CopyValue, WorkerStamp } from './shared'
import { WorkerDetailView } from './detail'

export type AdminSession = {
  api: AdminAPI
  session: number
  permissions: string[]
  ownerConnected: boolean
}

function parseListParams(q: URLSearchParams): WorkerListParams {
  const rawStatus = q.get('status') ?? ''
  const status = (workerStatuses as readonly string[]).includes(rawStatus) ? rawStatus : ''
  const agentType = (q.get('agent_type') ?? '').trim()
  const parsedLimit = Number(q.get('limit') ?? '20')
  const limit = [10, 20, 50, 100].includes(parsedLimit) ? parsedLimit : 20
  const cursor = q.get('cursor') ?? ''
  return { status, agentType, limit, cursor }
}

export function Component() {
  const { tr } = useLocale()
  const { workerID } = useParams()
  const admin = useAdminConnection()

  if (!admin.api) {
    return (
      <>
        <PageHeader
          title={tr('Workers')}
          description={tr('Monitor worker pool health, capabilities, heartbeats, and drain state.')}
        />
        <AdminConnectCard />
      </>
    )
  }

  if (!admin.permissions.includes('workers:read')) {
    return (
      <>
        <PageHeader
          title={tr('Workers')}
          description={tr('Monitor worker pool health, capabilities, heartbeats, and drain state.')}
        />
        <Card>
          <EmptyState
            icon={Server}
            title={tr('This Operator token does not have permission to view workers.')}
            description={tr(
              'Provide an Operator token with workers:read permission. Owner credentials are not required.',
            )}
          />
        </Card>
      </>
    )
  }

  return workerID ? (
    <WorkerDetailView
      key={`${admin.session}:${workerID}`}
      workerID={workerID}
      api={admin.api}
      session={admin.session}
      permissions={admin.permissions}
      ownerConnected={admin.ownerConnected}
    />
  ) : (
    <WorkerListView
      key={admin.session}
      api={admin.api}
      session={admin.session}
      permissions={admin.permissions}
      ownerConnected={admin.ownerConnected}
    />
  )
}

function WorkerListView({ api, session }: AdminSession) {
  const { tr, label } = useLocale()
  const navigate = useNavigate()
  const [q, setQ] = useSearchParams()
  const { state } = useLocation()
  const stack: string[] = state?.session === session ? (state.stack ?? []) : []
  const params = parseListParams(q)
  const [agentDraft, setAgentDraft] = useState(params.agentType)

  const summaryQuery = useWorkerSummary(api, session)
  const listQuery = useWorkerList(api, session, params)

  const summary = summaryQuery.data
  const page = listQuery.data
  const rows = page?.workers

  function updateQuery(key: string, value: string, nextStack = stack) {
    const copy = new URLSearchParams(q)
    if (value) copy.set(key, value)
    else copy.delete(key)
    const resetCursor = ['status', 'agent_type', 'limit'].includes(key)
    if (resetCursor) copy.delete('cursor')
    setQ(copy, { state: { session, stack: resetCursor ? [] : nextStack }, replace: key !== 'cursor' })
  }

  const backState = { session, search: q.toString(), stack }
  const hasFilters = Boolean(params.status || params.agentType)

  return (
    <>
      <PageHeader
        title={tr('Workers')}
        description={tr('Monitor worker pool health, capabilities, heartbeats, and drain state.')}
        action={
          <Button
            variant="outline"
            type="button"
            busy={summaryQuery.isFetching || listQuery.isFetching}
            onClick={() => {
              void summaryQuery.refetch()
              void listQuery.refetch()
            }}
          >
            <RefreshCw />
            {tr('Refresh')}
          </Button>
        }
      />

      {summaryQuery.error && (
        <Alert>
          {tr('Summary unavailable · showing list independently')}
          {summary && (
            <>
              {' · '}
              {tr('Sampled at')} <WorkerStamp at={summary.observed_at} />
            </>
          )}
        </Alert>
      )}

      {summary && (
        <>
          <div className="worker-metrics" aria-label="Worker pool summary">
            {(
              [
                ['Total workers', summary.total],
                ['Active', summary.active],
                ['Idle', summary.idle],
                ['Busy', summary.busy],
                ['Draining', summary.draining],
                ['Offline / unreachable', summary.unavailable],
              ] as const
            ).map(([k, val]) => (
              <Card key={k} className="worker-metric-card">
                <span className="worker-metric-label">{tr(k)}</span>
                <strong className="worker-metric-value">{val}</strong>
              </Card>
            ))}
          </div>
          <div className="worker-bar" style={{ marginBottom: '0.75rem' }}>
            <small>
              {tr('Sampled at')} <WorkerStamp at={summary.observed_at} />
            </small>
            <small>{tr('Registration and self-drain also update last_heartbeat_at.')}</small>
          </div>
        </>
      )}

      <Card className="worker-panel">
        <div className="worker-tools">
          <label>
            {tr('Status')}
            <Select
              aria-label={tr('Status')}
              value={params.status}
              onChange={(e) => updateQuery('status', e.target.value)}
            >
              <option value="">{tr('All statuses')}</option>
              {workerStatuses.map((st) => (
                <option key={st} value={st}>
                  {label(st)}
                </option>
              ))}
            </Select>
          </label>
          <form
            className="worker-tools"
            onSubmit={(e) => {
              e.preventDefault()
              updateQuery('agent_type', agentDraft.trim())
            }}
          >
            <label>
              {tr('Agent type')}
              <Input
                aria-label={tr('Filter by agent type')}
                placeholder={tr('Exact match')}
                value={agentDraft}
                onChange={(e) => setAgentDraft(e.target.value)}
              />
            </label>
            <Button variant="outline" type="submit">
              {tr('Apply')}
            </Button>
          </form>
          <label>
            {tr('Page size')}
            <Select
              aria-label={tr('Page size')}
              value={params.limit}
              onChange={(e) => updateQuery('limit', e.target.value)}
            >
              {[10, 20, 50, 100].map((v) => (
                <option key={v} value={v}>
                  {v}
                </option>
              ))}
            </Select>
          </label>
          <Button
            variant="ghost"
            type="button"
            onClick={() => {
              setAgentDraft('')
              setQ({}, { state: null })
            }}
          >
            {tr('Reset filters')}
          </Button>
        </div>

        <AdminProblem
          error={listQuery.error}
          stale={Boolean(rows)}
          sampledAt={page?.observed_at}
          retry={() => void listQuery.refetch()}
        />

        {listQuery.isPending && <LoadingState />}

        {rows && (
          <>
            <div className="worker-bar">
              <small>
                {tr('Sampled at')} <WorkerStamp at={page.observed_at} />
              </small>
            </div>
            {rows.length === 0 ? (
              <EmptyState
                icon={Server}
                title={
                  hasFilters
                    ? tr('No workers match the current filters')
                    : tr('No workers registered')
                }
                description={
                  hasFilters
                    ? tr('Try clearing status or agent type filters.')
                    : tr('Start a worker process pointing to this Runtime to see it here.')
                }
              />
            ) : (
              <Table className="worker-table">
                <thead>
                  <tr>
                    <th>{tr('Worker ID')}</th>
                    <th>{tr('Status')}</th>
                    <th className="col-hide-sm">{tr('Heartbeat')}</th>
                    <th className="col-hide-sm">{tr('Slots')}</th>
                    <th className="col-hide-sm">{tr('Capabilities')}</th>
                    <th className="col-hide-sm">{tr('Registered')}</th>
                    <th className="col-hide-sm">{tr('Drain state')}</th>
                    <th aria-label={tr('Open')} />
                  </tr>
                </thead>
                <tbody>
                  {rows.map((w) => {
                    const to = '/workers/' + encodeURIComponent(w.worker_id)
                    return (
                      <tr
                        key={w.worker_id}
                        onClick={(e) => {
                          if (!(e.target as Element).closest('a,button')) {
                            void navigate(to, { state: backState })
                          }
                        }}
                      >
                        <td>
                          <div className="flex items-center">
                            <Link
                              to={to}
                              state={backState}
                              title={w.worker_id}
                              className="worker-link font-mono truncate"
                            >
                              {w.worker_id}
                            </Link>
                            <CopyValue value={w.worker_id} ariaLabel={tr('Copy worker ID')} />
                          </div>
                        </td>
                        <td>
                          <div className="worker-status-stack">
                            <StatusBadge status={w.status} />
                            {w.heartbeat_expired && (
                              <StatusBadge status="expired" />
                            )}
                          </div>
                        </td>
                        <td className="col-hide-sm">
                          <div>
                            <WorkerStamp at={w.last_heartbeat_at} />
                          </div>
                          <small>
                            {w.heartbeat_expired ? tr('Heartbeat expired') : tr('Heartbeat OK')}
                          </small>
                        </td>
                        <td className="col-hide-sm font-mono">
                          {w.active_lease_count} / {w.max_concurrency}
                        </td>
                        <td className="col-hide-sm">
                          <CapabilityList capabilities={w.capabilities} />
                        </td>
                        <td className="col-hide-sm">
                          <WorkerStamp at={w.registered_at} />
                        </td>
                        <td className="col-hide-sm">
                          {w.status === 'draining' ? tr('Draining') : tr('Not draining')}
                        </td>
                        <td>
                          <ChevronRight size={16} />
                        </td>
                      </tr>
                    )
                  })}
                </tbody>
              </Table>
            )}

            {(stack.length > 0 || page.next_cursor) && (
              <div className="worker-pager">
                <Button
                  variant="outline"
                  type="button"
                  disabled={stack.length === 0}
                  onClick={() => {
                    const prev = stack[stack.length - 1] ?? ''
                    updateQuery('cursor', prev, stack.slice(0, -1))
                  }}
                >
                  {tr('Previous page')}
                </Button>
                <Button
                  variant="outline"
                  type="button"
                  disabled={!page.next_cursor}
                  onClick={() => {
                    if (page.next_cursor) {
                      updateQuery('cursor', page.next_cursor, [...stack, params.cursor])
                    }
                  }}
                >
                  {tr('Next page')}
                </Button>
              </div>
            )}
          </>
        )}
      </Card>
    </>
  )
}
