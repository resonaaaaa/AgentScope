import { useEffect, useState } from 'react'
import { Link, useLocation } from 'react-router-dom'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { ArrowLeft, PowerOff, RefreshCw } from 'lucide-react'
import { useLocale } from '@/i18n'
import {
  adminQueryKey,
  useWorkerAttempts,
  useWorkerDetail,
  useWorkerHeartbeats,
} from '@/hooks/use-workers'
import type { AdminAPI, WorkerDetail } from '@/api/workers'
import { APIError } from '@/api/errors'
import { PageHeader, StatusBadge } from '@/components/common'
import {
  Alert,
  Button,
  Card,
  Dialog,
  DialogContent,
  Separator,
  Table,
  toast,
} from '@/components/ui'
import { EmptyState, LoadingState } from '@/components/feedback'
import { AdminProblem, CapabilityList, CopyValue, WorkerStamp } from './shared'

const OBSERVE_TIMEOUT_MS = 5 * 60 * 1000

type DrainObservation = {
  registrationID: string
  startedAt: number
  timedOut: boolean
}

type ConfirmSnapshot = {
  registrationID: string
  activeLeaseCount: number
}

export function WorkerDetailView({
  workerID,
  api,
  session,
  permissions,
  ownerConnected,
}: {
  workerID: string
  api: AdminAPI
  session: number
  permissions: string[]
  ownerConnected: boolean
}) {
  const { tr, label } = useLocale()
  const qc = useQueryClient()
  const { state } = useLocation()
  const backSearch =
    state && typeof state === 'object' && 'session' in state && state.session === session && 'search' in state && typeof state.search === 'string' && state.search
      ? `?${state.search}`
      : ''

  const [observation, setObservation] = useState<DrainObservation | null>(null)
  const [unconfirmedRegID, setUnconfirmedRegID] = useState<string | null>(null)
  const [reregisteredNotice, setReregisteredNotice] = useState(false)
  const [drainError, setDrainError] = useState<APIError | null>(null)
  const [confirmOpen, setConfirmOpen] = useState(false)
  const [confirmSnap, setConfirmSnap] = useState<ConfirmSnapshot | null>(null)

  const [attemptsLoaded, setAttemptsLoaded] = useState(false)
  const [attemptsCursor, setAttemptsCursor] = useState('')
  const [attemptsStack, setAttemptsStack] = useState<string[]>([])

  const [heartbeatsLoaded, setHeartbeatsLoaded] = useState(false)
  const [heartbeatsCursor, setHeartbeatsCursor] = useState('')
  const [heartbeatsStack, setHeartbeatsStack] = useState<string[]>([])

  const observingDrain = Boolean(observation && !observation.timedOut)

  const detailQuery = useWorkerDetail(api, session, workerID, observingDrain)
  const attemptsQuery = useWorkerAttempts(
    api,
    session,
    workerID,
    { limit: 20, cursor: attemptsCursor },
    attemptsLoaded,
  )
  const heartbeatsQuery = useWorkerHeartbeats(
    api,
    session,
    workerID,
    { limit: 20, cursor: heartbeatsCursor },
    heartbeatsLoaded,
  )

  const detail = detailQuery.data
  const worker = detail?.worker
  const canDrainPerm = permissions.includes('workers:drain')
  const canTriggerDrain = Boolean(
    canDrainPerm &&
      worker &&
      worker.status === 'active' &&
      !worker.heartbeat_expired,
  )

  // Observe drain completion / offline / re-registration transitions.
  useEffect(() => {
    if (!worker) return
    if (unconfirmedRegID) {
      if (worker.registration_id !== unconfirmedRegID) {
        setUnconfirmedRegID(null)
        setReregisteredNotice(true)
      } else if (worker.status === 'draining') {
        setUnconfirmedRegID(null)
        setObservation({ registrationID: worker.registration_id, startedAt: Date.now(), timedOut: false })
      } else if (worker.status === 'offline') {
        setUnconfirmedRegID(null)
      }
    }
    if (!observation) return
    if (worker.registration_id !== observation.registrationID) {
      setObservation(null)
      setReregisteredNotice(true)
      return
    }
    if (worker.status === 'offline' || (worker.status === 'draining' && worker.active_lease_count === 0)) {
      setObservation(null)
    }
  }, [worker, observation, unconfirmedRegID])

  // Stop 5s fast polling after observation timeout.
  useEffect(() => {
    if (!observation || observation.timedOut) return
    const elapsed = Date.now() - observation.startedAt
    const remaining = Math.max(0, OBSERVE_TIMEOUT_MS - elapsed)
    const timer = setTimeout(() => {
      setObservation((prev) => (prev ? { ...prev, timedOut: true } : null))
    }, remaining)
    return () => clearTimeout(timer)
  }, [observation])

  const drainMutation = useMutation({
    retry: false,
    mutationFn: (expectedRegistrationID: string) =>
      api.drainWorker(workerID, expectedRegistrationID),
    onSuccess: (res) => {
      setDrainError(null)
      setUnconfirmedRegID(null)
      setReregisteredNotice(false)
      setConfirmOpen(false)
      setConfirmSnap(null)
      qc.setQueryData<WorkerDetail>(adminQueryKey('worker-detail', session, { workerID }), (prev) =>
        prev ? { ...prev, observed_at: res.observed_at, worker: res.worker } : prev,
      )
      toast(res.changed ? tr('Worker is draining') : tr('Worker was already draining'))
      if (res.worker.status === 'draining' && res.worker.active_lease_count > 0) {
        setObservation({
          registrationID: res.worker.registration_id,
          startedAt: Date.now(),
          timedOut: false,
        })
      }
      void qc.invalidateQueries({ queryKey: adminQueryKey('worker-detail', session, { workerID }) })
      void qc.invalidateQueries({ queryKey: adminQueryKey('worker-summary', session) })
      void qc.invalidateQueries({ queryKey: [`admin:workers`, session] })
      if (attemptsLoaded) {
        void qc.invalidateQueries({ queryKey: [`admin:worker-attempts`, session] })
      }
    },
    onError: (err, expectedRegistrationID) => {
      const apiErr = err instanceof APIError ? err : null
      if (apiErr?.code === 'cancelled') return
      setConfirmOpen(false)
      setConfirmSnap(null)
      if (!apiErr || apiErr.status === 0) {
        setDrainError(null)
        setUnconfirmedRegID(expectedRegistrationID)
        void detailQuery.refetch()
        return
      }
      setDrainError(apiErr)
      if (apiErr.status === 404) {
        qc.removeQueries({ queryKey: adminQueryKey('worker-detail', session, { workerID }) })
        return
      }
      if (apiErr.status === 409) {
        void detailQuery.refetch()
      }
    },
  })

  const confirmChanged = Boolean(
    confirmOpen &&
      confirmSnap &&
      worker &&
      (worker.registration_id !== confirmSnap.registrationID ||
        worker.active_lease_count !== confirmSnap.activeLeaseCount),
  )

  return (
    <>
      <PageHeader
        title={workerID}
        description={tr('Monitor worker pool health, capabilities, heartbeats, and drain state.')}
        action={
          <div className="cluster">
            <Link to={`/workers${backSearch}`} className="button outline-btn">
              <ArrowLeft />
              {tr('Back to workers')}
            </Link>
            <Button
              variant="outline"
              type="button"
              busy={detailQuery.isFetching}
              onClick={() => void detailQuery.refetch()}
            >
              <RefreshCw />
              {tr('Refresh')}
            </Button>
            {canDrainPerm && (
              <Button
                type="button"
                disabled={!canTriggerDrain || drainMutation.isPending}
                onClick={() => {
                  if (!worker) return
                  setDrainError(null)
                  setConfirmSnap({
                    registrationID: worker.registration_id,
                    activeLeaseCount: worker.active_lease_count,
                  })
                  setConfirmOpen(true)
                }}
              >
                <PowerOff />
                {tr('Drain worker')}
              </Button>
            )}
          </div>
        }
      />

      {!canDrainPerm && (
        <Alert>{tr('Read-only operator · drain requires workers:drain permission')}</Alert>
      )}

      {reregisteredNotice && (
        <Alert>
          {tr('Worker re-registered with a new registration ID. Previous drain observation ended.')}
        </Alert>
      )}

      {unconfirmedRegID && (
        <Alert>
          <strong>{tr('Drain result unconfirmed')}</strong>
          <div>
            {tr(
              'The request response was lost. Checking the latest state for this registration before taking further action.',
            )}
          </div>
          <Button variant="outline" type="button" onClick={() => void detailQuery.refetch()}>
            {tr('Check latest state')}
          </Button>
        </Alert>
      )}

      {drainError && (
        <Alert>
          <strong>
            {drainError.status || ''} {drainError.code}
          </strong>
          <div>{label(drainError.message)}</div>
          {drainError.requestID && (
            <code>
              {tr('Request')} {drainError.requestID}
            </code>
          )}
        </Alert>
      )}

      {observation?.timedOut && (
        <Alert>
          {tr(
            'Observation timed out. Please verify remaining leases and attempt history manually.',
          )}
        </Alert>
      )}

      {observingDrain && worker?.status === 'draining' && (
        <Alert>{tr('Observing drain progress (refreshing every 5s)')}</Alert>
      )}

      <AdminProblem
        error={detailQuery.error}
        stale={Boolean(detail)}
        sampledAt={detail?.observed_at}
        retry={() => void detailQuery.refetch()}
      />

      {detailQuery.isPending && <LoadingState />}

      {detail && worker && (
        <div className="worker-panel">
          {worker.status === 'draining' && (
            <Alert>
              {worker.active_lease_count > 0
                ? tr('Draining · {count} active lease(s) remaining', {
                    count: worker.active_lease_count,
                  })
                : tr('Draining · no active leases remaining')}
            </Alert>
          )}
          {worker.status === 'offline' && <Alert>{tr('Worker is offline')}</Alert>}

          <Card className="worker-panel">
            <div className="worker-bar">
              <div className="worker-status-stack">
                <StatusBadge status={worker.status} />
                {worker.heartbeat_expired && <StatusBadge status="expired" />}
              </div>
              <small>
                {tr('Sampled at')} <WorkerStamp at={detail.observed_at} />
              </small>
            </div>
            <dl className="worker-meta-grid">
              <div>
                <dt>{tr('Worker ID')}</dt>
                <dd className="flex items-center font-mono">
                  <span>{worker.worker_id}</span>
                  <CopyValue value={worker.worker_id} ariaLabel={tr('Copy worker ID')} />
                </dd>
              </div>
              <div>
                <dt>{tr('Registration ID')}</dt>
                <dd className="flex items-center font-mono">
                  <span>{worker.registration_id}</span>
                  <CopyValue value={worker.registration_id} ariaLabel={tr('Copy ID')} />
                </dd>
              </div>
              <div>
                <dt>{tr('Registered')}</dt>
                <dd>
                  <WorkerStamp at={worker.registered_at} />
                </dd>
              </div>
              <div>
                <dt>{tr('Heartbeat')}</dt>
                <dd>
                  <div>
                    <WorkerStamp at={worker.last_heartbeat_at} />
                  </div>
                  <small>
                    {worker.heartbeat_expired ? tr('Heartbeat expired') : tr('Heartbeat OK')}
                  </small>
                </dd>
              </div>
              <div>
                <dt>{tr('Slots')}</dt>
                <dd className="font-mono">
                  {worker.active_lease_count} / {worker.max_concurrency}
                </dd>
              </div>
              <div>
                <dt>{tr('Drain state')}</dt>
                <dd>{worker.status === 'draining' ? tr('Draining') : tr('Not draining')}</dd>
              </div>
            </dl>
            <small>{tr('Registration and self-drain also update last_heartbeat_at.')}</small>
            <Separator />
            <div>
              <h3>{tr('Capabilities')}</h3>
              <CapabilityList capabilities={worker.capabilities} />
            </div>
          </Card>

          <Card className="worker-panel">
            <div className="worker-bar">
              <h3>
                {tr('Active leases')} ({detail.leases.length})
              </h3>
              {!ownerConnected && (
                <small>{tr('Connect an Owner session in Settings to open Task details.')}</small>
              )}
            </div>
            {detail.leases.length === 0 ? (
              <p>{tr('No active leases')}</p>
            ) : (
              <Table>
                <thead>
                  <tr>
                    <th>{tr('Task ID')}</th>
                    <th>{tr('Attempt ID')}</th>
                    <th>{tr('Expires at')}</th>
                  </tr>
                </thead>
                <tbody>
                  {detail.leases.map((lease) => (
                    <tr key={lease.attempt_id}>
                      <td className="font-mono">
                        <div className="flex items-center">
                          {ownerConnected ? (
                            <Link to={`/tasks/${encodeURIComponent(lease.task_id)}`}>
                              {lease.task_id}
                            </Link>
                          ) : (
                            <span>{lease.task_id}</span>
                          )}
                          <CopyValue value={lease.task_id} ariaLabel={tr('Copy ID')} />
                        </div>
                      </td>
                      <td className="font-mono">
                        <div className="flex items-center">
                          <span>{lease.attempt_id}</span>
                          <CopyValue value={lease.attempt_id} ariaLabel={tr('Copy ID')} />
                        </div>
                      </td>
                      <td>
                        <WorkerStamp at={lease.expires_at} />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </Table>
            )}
          </Card>

          <Card className="worker-panel">
            <div className="worker-bar">
              <div>
                <h3>{tr('Heartbeat history')}</h3>
                <small>
                  {tr(
                    'Best-effort samples collected on real heartbeats only. Missing samples do not imply offline.',
                  )}
                </small>
              </div>
              <Button
                variant="outline"
                type="button"
                busy={heartbeatsQuery.isFetching}
                onClick={() => {
                  if (!heartbeatsLoaded) setHeartbeatsLoaded(true)
                  else void heartbeatsQuery.refetch()
                }}
              >
                {heartbeatsLoaded ? tr('Refresh') : tr('Load heartbeat history')}
              </Button>
            </div>
            {heartbeatsLoaded && (
              <>
                <AdminProblem
                  error={heartbeatsQuery.error}
                  stale={Boolean(heartbeatsQuery.data)}
                  retry={() => void heartbeatsQuery.refetch()}
                />
                {heartbeatsQuery.isPending && <LoadingState />}
                {heartbeatsQuery.data && (
                  <>
                    <div className="worker-bar">
                      <small>
                        {tr('Retention window')}:{' '}
                        {Math.round(heartbeatsQuery.data.retention_seconds / 3600)} {tr('hours')}
                      </small>
                      <small>
                        {tr('Collection started')}:{' '}
                        <WorkerStamp at={heartbeatsQuery.data.collection_started_at} />
                      </small>
                    </div>
                    {heartbeatsQuery.data.heartbeats.length === 0 ? (
                      <EmptyState
                        title={tr('No heartbeat samples recorded in the retention window.')}
                        description={tr(
                          'Best-effort samples collected on real heartbeats only. Missing samples do not imply offline.',
                        )}
                      />
                    ) : (
                      <Table>
                        <thead>
                          <tr>
                            <th>{tr('Received at')}</th>
                            <th>{tr('Status')}</th>
                            <th>{tr('Registration ID')}</th>
                            <th>{tr('Registered')}</th>
                          </tr>
                        </thead>
                        <tbody>
                          {heartbeatsQuery.data.heartbeats.flatMap((sample, idx, list) => {
                            const rows = []
                            const prevSample = idx > 0 ? list[idx - 1] : undefined
                            if (
                              prevSample &&
                              prevSample.registration_id !== sample.registration_id
                            ) {
                              rows.push(
                                <tr
                                  key={`boundary-${sample.received_at}-${idx}`}
                                  className="worker-boundary-row"
                                >
                                  <td colSpan={4}>{tr('Registration boundary')}</td>
                                </tr>,
                              )
                            }
                            rows.push(
                              <tr key={`${sample.received_at}-${sample.registration_id}-${idx}`}>
                                <td>
                                  <WorkerStamp at={sample.received_at} />
                                </td>
                                <td>
                                  <StatusBadge status={sample.status} />
                                </td>
                                <td className="font-mono">{sample.registration_id}</td>
                                <td>
                                  <WorkerStamp at={sample.registered_at} />
                                </td>
                              </tr>,
                            )
                            return rows
                          })}
                        </tbody>
                      </Table>
                    )}
                    {(heartbeatsStack.length > 0 || heartbeatsQuery.data.next_cursor) && (
                      <div className="worker-pager">
                        <Button
                          variant="outline"
                          type="button"
                          disabled={heartbeatsStack.length === 0}
                          onClick={() => {
                            const prev = heartbeatsStack[heartbeatsStack.length - 1] ?? ''
                            setHeartbeatsStack((s) => s.slice(0, -1))
                            setHeartbeatsCursor(prev)
                          }}
                        >
                          {tr('Previous page')}
                        </Button>
                        <Button
                          variant="outline"
                          type="button"
                          disabled={!heartbeatsQuery.data.next_cursor}
                          onClick={() => {
                            const next = heartbeatsQuery.data?.next_cursor
                            if (next) {
                              setHeartbeatsStack((s) => [...s, heartbeatsCursor])
                              setHeartbeatsCursor(next)
                            }
                          }}
                        >
                          {tr('Next page')}
                        </Button>
                      </div>
                    )}
                  </>
                )}
              </>
            )}
          </Card>

          <Card className="worker-panel">
            <div className="worker-bar">
              <div>
                <h3>{tr('Execution history')}</h3>
                <small>{tr('Covers all registrations for this Worker ID.')}</small>
              </div>
              <Button
                variant="outline"
                type="button"
                busy={attemptsQuery.isFetching}
                onClick={() => {
                  if (!attemptsLoaded) setAttemptsLoaded(true)
                  else void attemptsQuery.refetch()
                }}
              >
                {attemptsLoaded ? tr('Refresh') : tr('Load execution history')}
              </Button>
            </div>
            {attemptsLoaded && (
              <>
                <AdminProblem
                  error={attemptsQuery.error}
                  stale={Boolean(attemptsQuery.data)}
                  retry={() => void attemptsQuery.refetch()}
                />
                {attemptsQuery.isPending && <LoadingState />}
                {attemptsQuery.data && (
                  <>
                    {attemptsQuery.data.attempts.length === 0 ? (
                      <EmptyState
                        title={tr('No execution attempts recorded for this worker.')}
                        description={tr('Covers all registrations for this Worker ID.')}
                      />
                    ) : (
                      <Table>
                        <thead>
                          <tr>
                            <th>{tr('Task ID')}</th>
                            <th>{tr('Attempt')}</th>
                            <th>{tr('Status')}</th>
                            <th>{tr('Run ID')}</th>
                            <th>{tr('Created')}</th>
                            <th>{tr('Error code')}</th>
                          </tr>
                        </thead>
                        <tbody>
                          {attemptsQuery.data.attempts.map((a) => (
                            <tr key={a.attempt_id}>
                              <td className="font-mono">
                                <div className="flex items-center">
                                  {ownerConnected ? (
                                    <Link to={`/tasks/${encodeURIComponent(a.task_id)}`}>
                                      {a.task_id}
                                    </Link>
                                  ) : (
                                    <span>{a.task_id}</span>
                                  )}
                                  <CopyValue value={a.task_id} ariaLabel={tr('Copy ID')} />
                                </div>
                              </td>
                              <td className="font-mono">
                                #{a.attempt_number}{' '}
                                {ownerConnected ? (
                                  <Link
                                    to={`/executions/${encodeURIComponent(a.task_id)}/attempts/${encodeURIComponent(a.attempt_id)}`}
                                  >
                                    ({a.attempt_id.slice(0, 8)})
                                  </Link>
                                ) : (
                                  <small>({a.attempt_id.slice(0, 8)})</small>
                                )}
                              </td>
                              <td>
                                <StatusBadge status={a.status} />
                              </td>
                              <td className="font-mono">{a.run_id ?? '—'}</td>
                              <td>
                                <WorkerStamp at={a.created_at} />
                              </td>
                              <td className="font-mono">{a.error_code || '—'}</td>
                            </tr>
                          ))}
                        </tbody>
                      </Table>
                    )}
                    {(attemptsStack.length > 0 || attemptsQuery.data.next_cursor) && (
                      <div className="worker-pager">
                        <Button
                          variant="outline"
                          type="button"
                          disabled={attemptsStack.length === 0}
                          onClick={() => {
                            const prev = attemptsStack[attemptsStack.length - 1] ?? ''
                            setAttemptsStack((s) => s.slice(0, -1))
                            setAttemptsCursor(prev)
                          }}
                        >
                          {tr('Previous page')}
                        </Button>
                        <Button
                          variant="outline"
                          type="button"
                          disabled={!attemptsQuery.data.next_cursor}
                          onClick={() => {
                            const next = attemptsQuery.data?.next_cursor
                            if (next) {
                              setAttemptsStack((s) => [...s, attemptsCursor])
                              setAttemptsCursor(next)
                            }
                          }}
                        >
                          {tr('Next page')}
                        </Button>
                      </div>
                    )}
                  </>
                )}
              </>
            )}
          </Card>

          <Dialog.Root
            open={confirmOpen}
            onOpenChange={(open) => {
              if (!drainMutation.isPending) {
                setConfirmOpen(open)
                if (!open) setConfirmSnap(null)
              }
            }}
          >
            <DialogContent>
              <Dialog.Title>{tr('Drain this worker?')}</Dialog.Title>
              <Dialog.Description className="my-4">
                {tr(
                  'Draining stops new task assignments immediately. Existing leases remain active until completion or shutdown grace timeout, after which in-flight executions may be cancelled.',
                )}
              </Dialog.Description>
              <dl className="worker-meta-grid" style={{ marginBottom: '1rem' }}>
                <div>
                  <dt>{tr('Worker ID')}</dt>
                  <dd className="font-mono">{worker.worker_id}</dd>
                </div>
                <div>
                  <dt>{tr('Registration ID')}</dt>
                  <dd className="font-mono">{worker.registration_id}</dd>
                </div>
                <div>
                  <dt>{tr('Registered')}</dt>
                  <dd>
                    <WorkerStamp at={worker.registered_at} />
                  </dd>
                </div>
                <div>
                  <dt>{tr('Active leases')}</dt>
                  <dd className="font-mono">{worker.active_lease_count}</dd>
                </div>
              </dl>
              {confirmChanged && (
                <Alert>
                  {tr(
                    'Worker details changed since opening this dialog. Review the latest registration ID and active lease count before confirming.',
                  )}
                </Alert>
              )}
              <div className="actions">
                <Button
                  type="button"
                  busy={drainMutation.isPending}
                  onClick={() => {
                    if (confirmChanged) {
                      setConfirmSnap({
                        registrationID: worker.registration_id,
                        activeLeaseCount: worker.active_lease_count,
                      })
                      return
                    }
                    drainMutation.mutate(worker.registration_id)
                  }}
                >
                  {confirmChanged ? tr('Re-confirm drain') : tr('Confirm drain')}
                </Button>
                <Dialog.Close asChild>
                  <Button variant="outline" type="button" disabled={drainMutation.isPending}>
                    {tr('Cancel')}
                  </Button>
                </Dialog.Close>
              </div>
            </DialogContent>
          </Dialog.Root>
        </div>
      )}
    </>
  )
}
