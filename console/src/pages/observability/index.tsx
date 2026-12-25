import { useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { Activity, Pause, Play, RefreshCw } from 'lucide-react'
import { useLocale } from '@/i18n'
import { useAdminConnection } from '@/app/connection'
import { health as probeHealth } from '@/api/health'
import {
  metricsGroups,
  metricsWindows,
  type MetricsGroup,
  type MetricsWindow,
} from '@/api/observability'
import {
  useObservabilityHealth,
  useObservabilityMetrics,
  useObservabilitySnapshot,
} from '@/hooks/use-observability'
import { PageHeader, StatusBadge } from '@/components/common'
import { Alert, Button, Card, Select, Separator } from '@/components/ui'
import { EmptyState, LoadingState } from '@/components/feedback'
import { Stamp } from '@/pages/tasks/shared'
import { AdminConnectCard } from '@/pages/workers/connect'
import { AdminProblem } from '@/pages/workers/shared'
import { MetricChartCard } from './metric-chart'
import { TraceLookupSection } from './trace-lookup'
import './observability.css'

const groupLabels: Record<MetricsGroup, 'Tasks metrics' | 'Attempts metrics' | 'Workers process metrics' | 'Outbox metrics' | 'SSE metrics'> = {
  tasks: 'Tasks metrics',
  attempts: 'Attempts metrics',
  workers: 'Workers process metrics',
  outbox: 'Outbox metrics',
  sse: 'SSE metrics',
}

export function Component() {
  const { tr } = useLocale()
  const admin = useAdminConnection()
  const [searchParams] = useSearchParams()
  const taskFromQuery = searchParams.get('task') ?? undefined
  const attemptFromQuery = searchParams.get('attempt') ?? undefined

  const [windowVal, setWindowVal] = useState<MetricsWindow>('15m')
  const [activeGroup, setActiveGroup] = useState<MetricsGroup>('tasks')
  const [paused, setPaused] = useState(false)

  const liveProbe = useQuery({
    queryKey: ['health-live', admin.origin],
    queryFn: ({ signal }) => probeHealth(admin.origin, 'live', signal),
    refetchInterval: paused ? false : 15000,
    retry: false,
  })
  const readyProbe = useQuery({
    queryKey: ['health-ready', admin.origin],
    queryFn: ({ signal }) => probeHealth(admin.origin, 'ready', signal),
    refetchInterval: paused ? false : 15000,
    retry: false,
  })

  const hasObsPerm = Boolean(admin.api && admin.permissions.includes('observability:read'))

  const healthQuery = useObservabilityHealth(admin.api, admin.session, hasObsPerm, paused)
  const snapshotQuery = useObservabilitySnapshot(admin.api, admin.session, hasObsPerm, paused)
  const metricsQuery = useObservabilityMetrics(
    admin.api,
    admin.session,
    activeGroup,
    windowVal,
    hasObsPerm,
    paused,
  )

  const healthData = healthQuery.data
  const snapData = snapshotQuery.data
  const metricsData = metricsQuery.data

  function refreshAll() {
    void liveProbe.refetch()
    void readyProbe.refetch()
    if (hasObsPerm) {
      void healthQuery.refetch()
      void snapshotQuery.refetch()
      void metricsQuery.refetch()
    }
  }

  return (
    <div className="obs-stack">
      <PageHeader
        title={tr('Observability')}
        description={tr(
          'Monitor system health, outbox delivery, SSE connections, metrics, and trace lookup.',
        )}
        action={
          <div className="cluster">
            {hasObsPerm && (
              <Select
                aria-label={tr('Time window')}
                value={windowVal}
                onChange={(e) => {
                  const v = e.target.value
                  if ((metricsWindows as readonly string[]).includes(v)) {
                    setWindowVal(v as MetricsWindow)
                  }
                }}
              >
                {metricsWindows.map((w) => (
                  <option key={w} value={w}>
                    {w}
                  </option>
                ))}
              </Select>
            )}
            <Button variant="outline" type="button" onClick={() => setPaused((p) => !p)}>
              {paused ? <Play /> : <Pause />}
              {paused ? tr('Resume refresh') : tr('Pause refresh')}
            </Button>
            <Button
              variant="outline"
              type="button"
              busy={healthQuery.isFetching || snapshotQuery.isFetching || metricsQuery.isFetching}
              onClick={refreshAll}
            >
              <RefreshCw />
              {tr('Refresh')}
            </Button>
          </div>
        }
      />

      <Card className="obs-stack">
        <div className="worker-bar">
          <h2>{tr('Anonymous Runtime probes')}</h2>
          {healthData && (
            <small>
              {tr('Deployment environment')}: <code>{healthData.deployment_env}</code> ·{' '}
              {tr('Instance ID')}: <code>{healthData.instance_id}</code>
            </small>
          )}
        </div>
        <div className="obs-health-grid">
          <div className="obs-health-card">
            <span className="worker-metric-label">{tr('Liveness')}</span>
            <StatusBadge
              status={liveProbe.isSuccess ? 'healthy' : liveProbe.isPending ? 'initializing' : 'unhealthy'}
            />
          </div>
          <div className="obs-health-card">
            <span className="worker-metric-label">{tr('Readiness')}</span>
            <StatusBadge
              status={readyProbe.isSuccess ? 'healthy' : readyProbe.isPending ? 'initializing' : 'unhealthy'}
            />
          </div>
        </div>
      </Card>

      {!admin.api ? (
        <>
          <Alert>
            {tr(
              'Connect an Operator token with observability:read permission to view deployment health and metrics.',
            )}
          </Alert>
          <AdminConnectCard />
        </>
      ) : !hasObsPerm ? (
        <Card>
          <EmptyState
            icon={Activity}
            title={tr('This Operator token does not have observability:read permission.')}
            description={tr(
              'Connect an Operator token with observability:read permission to view deployment health and metrics.',
            )}
          />
        </Card>
      ) : (
        <>
          <Card className="obs-stack">
            <div className="worker-bar">
              <h2>{tr('System health')}</h2>
              {healthData && (
                <small>
                  {tr('Sampled at')} <Stamp at={healthData.observed_at} />
                </small>
              )}
            </div>
            <AdminProblem
              error={healthQuery.error}
              stale={Boolean(healthData)}
              sampledAt={healthData?.observed_at}
              retry={() => void healthQuery.refetch()}
            />
            {healthQuery.isPending && <LoadingState />}
            {healthData && (
              <>
                <div className="obs-health-grid">
                  {Object.entries(healthData.components).map(([name, comp]) => (
                    <div key={name} className="obs-health-card">
                      <span className="worker-metric-label font-mono">{name}</span>
                      <StatusBadge status={comp.status} />
                      {comp.reason_code && <small className="font-mono">{comp.reason_code}</small>}
                    </div>
                  ))}
                </div>
                <Separator />
                <div>
                  <h3>{tr('Dispatcher progress')}</h3>
                  <dl className="exec-meta-grid">
                    <div>
                      <dt>{tr('Status')}</dt>
                      <dd>
                        <StatusBadge status={healthData.dispatcher.status} />
                      </dd>
                    </div>
                    <div>
                      <dt>{tr('Last poll')}</dt>
                      <dd>
                        <Stamp at={healthData.dispatcher.last_poll_completed_at} />
                      </dd>
                    </div>
                    <div>
                      <dt>{tr('Last success')}</dt>
                      <dd>
                        <Stamp at={healthData.dispatcher.last_success_at} />
                      </dd>
                    </div>
                    <div>
                      <dt>{tr('Consecutive errors')}</dt>
                      <dd className="font-mono">{healthData.dispatcher.consecutive_errors}</dd>
                    </div>
                    <div>
                      <dt>{tr('Last batch')}</dt>
                      <dd className="font-mono">{healthData.dispatcher.last_batch_size}</dd>
                    </div>
                  </dl>
                </div>
              </>
            )}
          </Card>

          <Card className="obs-stack">
            <div className="worker-bar">
              <h2>{tr('Deployment snapshot')}</h2>
              {snapData && (
                <small>
                  {tr('Sampled at')} <Stamp at={snapData.observed_at} />
                </small>
              )}
            </div>
            <AdminProblem
              error={snapshotQuery.error}
              stale={Boolean(snapData)}
              sampledAt={snapData?.observed_at}
              retry={() => void snapshotQuery.refetch()}
            />
            {snapshotQuery.isPending && <LoadingState />}
            {snapData && (
              <div className="obs-snapshot-grid">
                <div className="obs-health-card">
                  <h3>{tr('Worker pool capacity')}</h3>
                  <dl className="exec-meta-grid">
                    <div>
                      <dt>{tr('Slot utilization')}</dt>
                      <dd className="obs-chart-value">
                        {snapData.worker_pool.utilization !== null &&
                        snapData.worker_pool.utilization !== undefined
                          ? `${(snapData.worker_pool.utilization * 100).toFixed(1)}%`
                          : tr('Not computable (no active capacity)')}
                      </dd>
                    </div>
                    <div>
                      <dt>{tr('Slots')}</dt>
                      <dd className="font-mono">
                        {snapData.worker_pool.used_slots} / {snapData.worker_pool.total_slots}
                      </dd>
                    </div>
                    <div>
                      <dt>{tr('Active')}</dt>
                      <dd className="font-mono">{snapData.worker_pool.active_workers}</dd>
                    </div>
                    <div>
                      <dt>{tr('Draining')}</dt>
                      <dd className="font-mono">{snapData.worker_pool.draining_workers}</dd>
                    </div>
                    <div>
                      <dt>{tr('Offline / unreachable')}</dt>
                      <dd className="font-mono">{snapData.worker_pool.unavailable_workers}</dd>
                    </div>
                  </dl>
                </div>

                <div className="obs-health-card">
                  <h3>{tr('Outbox backlog')}</h3>
                  <dl className="exec-meta-grid">
                    <div>
                      <dt>{tr('Undelivered total')}</dt>
                      <dd className="obs-chart-value">{snapData.outbox.undelivered_total}</dd>
                    </div>
                    <div>
                      <dt>{tr('Oldest pending age')}</dt>
                      <dd className="font-mono">
                        {snapData.outbox.oldest_pending_age_seconds !== null &&
                        snapData.outbox.oldest_pending_age_seconds !== undefined
                          ? `${snapData.outbox.oldest_pending_age_seconds.toFixed(2)}s`
                          : tr('Unknown')}
                      </dd>
                    </div>
                    <div>
                      <dt>{tr('Outbox pending')}</dt>
                      <dd className="font-mono">{snapData.outbox.pending}</dd>
                    </div>
                    <div>
                      <dt>{tr('Outbox claimed')}</dt>
                      <dd className="font-mono">{snapData.outbox.claimed}</dd>
                    </div>
                    <div>
                      <dt>{tr('Outbox failed')}</dt>
                      <dd className="font-mono">{snapData.outbox.failed}</dd>
                    </div>
                  </dl>
                  <small>
                    {tr('Outbox backlog rising? Check Dispatcher progress and failed delivery trends.')}
                  </small>
                </div>
              </div>
            )}
          </Card>

          <Card className="obs-stack">
            <div className="worker-bar">
              <h2>{tr('Metrics trends')}</h2>
              <small>{tr('Missing samples are shown as gaps and never filled with zero.')}</small>
            </div>
            <div className="exec-tabs" role="tablist">
              {metricsGroups.map((g) => (
                <Button
                  key={g}
                  type="button"
                  role="tab"
                  aria-selected={activeGroup === g}
                  variant={activeGroup === g ? 'default' : 'outline'}
                  onClick={() => setActiveGroup(g)}
                >
                  {tr(groupLabels[g])}
                </Button>
              ))}
            </div>
            <AdminProblem
              error={metricsQuery.error}
              stale={Boolean(metricsData)}
              sampledAt={metricsData?.end}
              retry={() => void metricsQuery.refetch()}
            />
            {metricsQuery.isPending && <LoadingState />}
            {metricsData && (
              <div className="obs-charts-grid">
                {metricsData.series.map((series) => (
                  <MetricChartCard key={`${metricsData.window}:${series.name}`} series={series} />
                ))}
              </div>
            )}
          </Card>
        </>
      )}

      <TraceLookupSection taskIDFromQuery={taskFromQuery} attemptIDFromQuery={attemptFromQuery} />
    </div>
  )
}
