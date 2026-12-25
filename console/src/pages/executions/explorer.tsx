import { useEffect, useState } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import { useMutation } from '@tanstack/react-query'
import { ArrowLeft, RefreshCw } from 'lucide-react'
import { useLocale } from '@/i18n'
import { terminal, type OwnerAPI } from '@/api/tasks'
import type { PreviewRequest, PreviewResponse } from '@/api/executions'
import {
  useAttemptRun,
  useAttemptRunHead,
  useExecutionSummary,
} from '@/hooks/use-executions'
import { PageHeader, StatusBadge } from '@/components/common'
import { Alert, Button, Card, Separator } from '@/components/ui'
import { EmptyState, LoadingState } from '@/components/feedback'
import { CopyID, Problem, Stamp } from '@/pages/tasks/shared'
import { TraceBadge } from './trace-badge'
import { PreviewPanel } from './preview-panel'
import { CallsTab, CheckpointsTab, EffectsTab, EventsTab } from './tabs'
import './executions.css'

type ExplorerTab = 'calls' | 'events' | 'checkpoints' | 'effects'

function parseTab(raw: string | null): ExplorerTab {
  if (raw === 'events' || raw === 'checkpoints' || raw === 'effects') return raw
  return 'calls'
}

export function ExecutionExplorer({
  api,
  session,
  taskID,
  attemptIDFromRoute,
}: {
  api: OwnerAPI
  session: number
  taskID: string
  attemptIDFromRoute?: string
}) {
  const { tr } = useLocale()
  const navigate = useNavigate()
  const [searchParams, setSearchParams] = useSearchParams()
  const activeTab = parseTab(searchParams.get('tab'))
  const highlightSeq = searchParams.get('seq') ?? undefined

  const [selectedAttemptID, setSelectedAttemptID] = useState<string | undefined>(
    attemptIDFromRoute,
  )
  const [userPinnedAttempt, setUserPinnedAttempt] = useState(Boolean(attemptIDFromRoute))
  const [locateCheckpointID, setLocateCheckpointID] = useState<string | undefined>(undefined)
  const [previewData, setPreviewData] = useState<PreviewResponse | null>(null)
  const [previewError, setPreviewError] = useState<unknown>(null)

  const execQuery = useExecutionSummary(api, session, taskID)
  const summary = execQuery.data
  const attempts = summary?.attempts ?? []

  // Sync route attemptID into state.
  useEffect(() => {
    if (attemptIDFromRoute) {
      setSelectedAttemptID(attemptIDFromRoute)
      setUserPinnedAttempt(true)
    }
  }, [attemptIDFromRoute])

  // Default to latest attempt when not pinned by user.
  const latestAttempt = attempts.length > 0 ? attempts[attempts.length - 1] : undefined
  const effectiveAttemptID = selectedAttemptID ?? latestAttempt?.attempt_id
  const selectedAttempt = attempts.find((a) => a.attempt_id === effectiveAttemptID)
  const invalidRouteAttempt = Boolean(
    summary && attemptIDFromRoute && !attempts.some((a) => a.attempt_id === attemptIDFromRoute),
  )
  const hasNewerAttempt = Boolean(
    userPinnedAttempt &&
      latestAttempt &&
      selectedAttempt &&
      latestAttempt.attempt_id !== selectedAttempt.attempt_id,
  )

  const runQuery = useAttemptRun(
    api,
    session,
    taskID,
    selectedAttempt?.attempt_id,
    Boolean(selectedAttempt),
  )
  const runData = runQuery.data
  const isRunLive = Boolean(
    selectedAttempt?.run_id &&
      runData &&
      (runData.recording_state === 'in_progress' ||
        (runData.recording_state === 'not_found' &&
          !['succeeded', 'failed', 'cancelled', 'lost'].includes(selectedAttempt.status))),
  )
  const headQuery = useAttemptRunHead(
    api,
    session,
    taskID,
    selectedAttempt?.attempt_id,
    isRunLive,
  )
  const newerHeadSeq =
    headQuery.data?.through_sequence &&
    runData?.through_sequence &&
    BigInt(headQuery.data.through_sequence) > BigInt(runData.through_sequence)
      ? headQuery.data.through_sequence
      : undefined

  // Terminal task retry up to 3 times with backoff if recording end is not yet visible.
  const taskIsTerminal = summary ? terminal(summary.task.status) : false
  useEffect(() => {
    if (!taskIsTerminal || !runData || runData.recording_state !== 'incomplete') return
    let cancelled = false
    const delays = [1000, 2000, 4000]
    let timer: ReturnType<typeof setTimeout> | undefined
    const step = (idx: number) => {
      if (cancelled || idx >= delays.length) return
      timer = setTimeout(() => {
        if (cancelled) return
        void runQuery.refetch().then((res) => {
          if (!cancelled && res.data?.recording_state === 'incomplete') {
            step(idx + 1)
          }
        })
      }, delays[idx])
    }
    step(0)
    return () => {
      cancelled = true
      if (timer) clearTimeout(timer)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [taskIsTerminal, selectedAttempt?.attempt_id, runData?.recording_state])

  // Clear preview on attempt switch.
  useEffect(() => {
    setPreviewData(null)
    setPreviewError(null)
    setLocateCheckpointID(undefined)
  }, [effectiveAttemptID, session])

  const previewMutation = useMutation({
    retry: false,
    mutationFn: (req: PreviewRequest) => api.previewExecution(taskID, req),
    onMutate: () => {
      setPreviewError(null)
      setPreviewData(null)
    },
    onSuccess: (res) => {
      setPreviewData(res)
      setPreviewError(null)
    },
    onError: (err) => {
      setPreviewData(null)
      setPreviewError(err)
    },
  })

  function selectAttempt(attemptID: string) {
    setSelectedAttemptID(attemptID)
    setUserPinnedAttempt(true)
    const nextParams = new URLSearchParams(searchParams)
    nextParams.delete('seq')
    void navigate(
      `/executions/${encodeURIComponent(taskID)}/attempts/${encodeURIComponent(attemptID)}${nextParams.toString() ? `?${nextParams}` : ''}`,
      { replace: false },
    )
  }

  function switchTab(tab: ExplorerTab, seq?: string) {
    const next = new URLSearchParams(searchParams)
    next.set('tab', tab)
    if (seq) next.set('seq', seq)
    else next.delete('seq')
    setSearchParams(next, { replace: true })
  }

  const recordingLabel = (state?: string) => {
    switch (state) {
      case 'complete':
        return tr('Recording complete')
      case 'in_progress':
        return tr('Recording in progress')
      case 'incomplete':
        return tr('Execution ended, recording incomplete')
      case 'unbound':
        return tr('No bound Run')
      case 'disabled':
        return tr('Recording disabled')
      case 'not_found':
        return tr('Recording not found')
      case 'unavailable':
        return tr('Recording unavailable')
      case 'corrupt':
        return tr('Recording corrupt or mismatched')
      case 'budget_exceeded':
        return tr('Recording exceeds budget')
      default:
        return state ?? '—'
    }
  }

  return (
    <>
      <div className="cluster mb-4">
        <Link className="cluster task-link" to="/executions">
          <ArrowLeft size={15} />
          {tr('Back to Executions')}
        </Link>
        <Link className="button outline-btn" to={`/tasks/${encodeURIComponent(taskID)}`}>
          {tr('Task details')}
        </Link>
        <Link
          className="button outline-btn"
          to={`/observability?task=${encodeURIComponent(taskID)}${selectedAttempt ? `&attempt=${encodeURIComponent(selectedAttempt.attempt_id)}` : ''}`}
        >
          {tr('Inspect in Observability')}
        </Link>
      </div>

      <PageHeader
        title={tr('Executions')}
        description={taskID}
        action={
          <div className="cluster">
            <CopyID id={taskID} />
            <Button
              variant="outline"
              type="button"
              busy={execQuery.isFetching || runQuery.isFetching}
              onClick={() => {
                void execQuery.refetch()
                if (selectedAttempt) void runQuery.refetch()
              }}
            >
              <RefreshCw />
              {tr('Refresh')}
            </Button>
          </div>
        }
      />

      <Problem
        error={execQuery.error}
        stale={Boolean(summary)}
        retry={() => void execQuery.refetch()}
      />
      {execQuery.isPending && <LoadingState />}

      {summary && (
        <div className="worker-panel">
          <Card>
            <div className="worker-bar">
              <div className="cluster">
                <strong>
                  {summary.task.agent_type} v{summary.task.agent_version} (s
                  {summary.task.schema_version})
                </strong>
                <StatusBadge status={summary.task.status} />
                {summary.task.error_code && (
                  <code className="font-mono">{summary.task.error_code}</code>
                )}
              </div>
              <div className="cluster">
                <small>{tr('Task Trace')}:</small>
                <TraceBadge traceID={summary.task.trace_id} label={tr('Task Trace')} />
              </div>
            </div>
            <Separator />
            <dl className="exec-meta-grid">
              <div>
                <dt>{tr('Created')}</dt>
                <dd>
                  <Stamp at={summary.task.created_at} />
                </dd>
              </div>
              <div>
                <dt>{tr('Started')}</dt>
                <dd>
                  <Stamp at={summary.task.started_at} />
                </dd>
              </div>
              <div>
                <dt>{tr('Finished')}</dt>
                <dd>
                  <Stamp at={summary.task.finished_at} />
                </dd>
              </div>
              <div>
                <dt>{tr('Attempt count')}</dt>
                <dd className="font-mono">{summary.task.attempt_count}</dd>
              </div>
              <div>
                <dt>{tr('Sampled at')}</dt>
                <dd>
                  <Stamp at={summary.observed_at} />
                </dd>
              </div>
            </dl>
          </Card>

          {invalidRouteAttempt && (
            <Alert>{tr('Invalid attempt link · attempt not found in this task')}</Alert>
          )}

          {hasNewerAttempt && latestAttempt && (
            <Alert>
              <Button
                variant="outline"
                type="button"
                onClick={() => selectAttempt(latestAttempt.attempt_id)}
              >
                {tr('Newer attempt available · click to inspect')} (#{latestAttempt.attempt_number})
              </Button>
            </Alert>
          )}

          {attempts.length === 0 ? (
            <Card>
              <EmptyState
                title={tr('Waiting for scheduler')}
                description={tr('No attempts have been leased for this task yet.')}
              />
            </Card>
          ) : (
            <div className="exec-layout">
              <aside className="exec-sidebar" aria-label={tr('Attempt history')}>
                <h3>{tr('Attempt history')}</h3>
                {attempts.map((a) => {
                  const selected = a.attempt_id === selectedAttempt?.attempt_id
                  return (
                    <button
                      key={a.attempt_id}
                      type="button"
                      className="exec-attempt-item"
                      data-selected={selected}
                      onClick={() => selectAttempt(a.attempt_id)}
                    >
                      <div className="exec-attempt-top">
                        <strong>#{a.attempt_number}</strong>
                        <StatusBadge status={a.status} />
                      </div>
                      <div className="exec-attempt-sub font-mono">
                        {a.worker_id ?? '—'}
                      </div>
                      <div className="exec-attempt-sub font-mono">
                        {a.run_id ? `Run ${a.run_id.slice(0, 8)}…` : tr('No bound Run')}
                      </div>
                      {a.current_lease && (
                        <div className="exec-attempt-sub">{tr('Current lease')}</div>
                      )}
                      {a.resume_checkpoint_id && (
                        <div className="exec-attempt-sub">
                          {a.resumed_at ? tr('Loaded at') : tr('Designated (not loaded)')}
                        </div>
                      )}
                    </button>
                  )
                })}
              </aside>

              <div className="exec-main">
                {selectedAttempt && (
                  <>
                    <Card className="worker-panel">
                      <div className="worker-bar">
                        <div className="cluster">
                          <h3>
                            {tr('Selected attempt')} #{selectedAttempt.attempt_number}
                          </h3>
                          <StatusBadge status={selectedAttempt.status} />
                          {selectedAttempt.error_code && (
                            <code className="font-mono">{selectedAttempt.error_code}</code>
                          )}
                        </div>
                        <div className="cluster">
                          <small>{tr('Attempt Trace')}:</small>
                          <TraceBadge
                            traceID={selectedAttempt.trace_id}
                            label={tr('Attempt Trace')}
                          />
                        </div>
                      </div>

                      <dl className="exec-meta-grid">
                        <div>
                          <dt>{tr('Attempt')}</dt>
                          <dd className="font-mono">{selectedAttempt.attempt_id}</dd>
                        </div>
                        <div>
                          <dt>{tr('Worker ID')}</dt>
                          <dd className="font-mono">{selectedAttempt.worker_id ?? '—'}</dd>
                        </div>
                        <div>
                          <dt>{tr('Run ID')}</dt>
                          <dd className="font-mono">
                            {selectedAttempt.run_id ?? tr('No bound Run')}
                          </dd>
                        </div>
                        <div>
                          <dt>{tr('Started')}</dt>
                          <dd>
                            <Stamp at={selectedAttempt.started_at} />
                          </dd>
                        </div>
                        <div>
                          <dt>{tr('Finished')}</dt>
                          <dd>
                            <Stamp at={selectedAttempt.finished_at} />
                          </dd>
                        </div>
                        <div>
                          <dt>{tr('Current lease')}</dt>
                          <dd>
                            {selectedAttempt.current_lease ? (
                              <>
                                {tr('Expires at')}{' '}
                                <Stamp at={selectedAttempt.current_lease.expires_at} />
                              </>
                            ) : (
                              tr('No active lease on this attempt')
                            )}
                          </dd>
                        </div>
                        {selectedAttempt.resume_checkpoint_id && (
                          <div>
                            <dt>{tr('Resume source')}</dt>
                            <dd>
                              <div className="font-mono">
                                {selectedAttempt.resume_checkpoint_id}
                              </div>
                              <small>
                                {selectedAttempt.resumed_at ? (
                                  <>
                                    {tr('Loaded at')} <Stamp at={selectedAttempt.resumed_at} />
                                  </>
                                ) : (
                                  tr('Designated (not loaded)')
                                )}
                              </small>{' '}
                              <Button
                                variant="ghost"
                                type="button"
                                onClick={() => {
                                  setLocateCheckpointID(selectedAttempt.resume_checkpoint_id)
                                  switchTab('checkpoints')
                                }}
                              >
                                {tr('Locate source checkpoint')}
                              </Button>
                            </dd>
                          </div>
                        )}
                      </dl>

                      <Separator />

                      <div className="worker-bar">
                        <div>
                          <strong>{tr('Recording status')}:</strong>{' '}
                          <span>{recordingLabel(runData?.recording_state)}</span>
                          {runData?.through_sequence && (
                            <small className="font-mono">
                              {' '}
                              · #{runData.through_sequence}
                            </small>
                          )}
                        </div>
                        {newerHeadSeq && (
                          <Button
                            variant="outline"
                            type="button"
                            onClick={() => void runQuery.refetch()}
                          >
                            {tr('New recording events available (through #{seq})', {
                              seq: newerHeadSeq,
                            })}{' '}
                            · {tr('Refresh window')}
                          </Button>
                        )}
                      </div>

                      <Problem
                        error={runQuery.error}
                        stale={Boolean(runData)}
                        retry={() => void runQuery.refetch()}
                      />

                      {runData?.inspect && runData.usage && (
                        <>
                          <div className="exec-stats-grid">
                            <div className="exec-stat-box">
                              <span>{tr('Model calls')}</span>
                              <strong>{runData.inspect.model_calls}</strong>
                            </div>
                            <div className="exec-stat-box">
                              <span>{tr('Tool calls')}</span>
                              <strong>{runData.inspect.tool_calls}</strong>
                            </div>
                            <div className="exec-stat-box">
                              <span>{tr('Pending calls')}</span>
                              <strong>{runData.inspect.pending}</strong>
                            </div>
                            <div className="exec-stat-box">
                              <span>{tr('Execution failures')}</span>
                              <strong>{runData.inspect.failures}</strong>
                            </div>
                            <div className="exec-stat-box">
                              <span>{tr('Business errors')}</span>
                              <strong>{runData.inspect.business_failures}</strong>
                            </div>
                            <div className="exec-stat-box">
                              <span>{tr('Confirmed tokens')}</span>
                              <strong>{runData.usage.confirmed_tokens}</strong>
                            </div>
                            <div className="exec-stat-box">
                              <span>{tr('Observed tokens')}</span>
                              <strong>{runData.usage.observed_tokens}</strong>
                            </div>
                            <div className="exec-stat-box">
                              <span>{tr('Usage status')}</span>
                              <strong>{runData.usage.status}</strong>
                            </div>
                          </div>
                          <small>
                            {tr(
                              'Confirmed and observed tokens are reported separately and never summed.',
                            )}
                          </small>
                          {runData.usage.calls.some((c) => c.conflict) && (
                            <Alert>
                              {tr('Usage conflict detected on {count} call(s)', {
                                count: runData.usage.calls.filter((c) => c.conflict).length,
                              })}
                            </Alert>
                          )}
                        </>
                      )}
                    </Card>

                    <Card className="worker-panel">
                      <div className="exec-tabs" role="tablist">
                        {(
                          [
                            ['calls', tr('Calls')],
                            ['events', tr('Events')],
                            ['checkpoints', tr('Checkpoints')],
                            ['effects', tr('Effect Journal')],
                          ] as const
                        ).map(([tabKey, tabLabel]) => (
                          <Button
                            key={tabKey}
                            type="button"
                            role="tab"
                            aria-selected={activeTab === tabKey}
                            variant={activeTab === tabKey ? 'default' : 'outline'}
                            onClick={() => switchTab(tabKey)}
                          >
                            {tabLabel}
                          </Button>
                        ))}
                      </div>

                      {activeTab === 'calls' && (
                        <CallsTab
                          key={`${selectedAttempt.attempt_id}:${runData?.through_sequence ?? ''}`}
                          api={api}
                          session={session}
                          taskID={taskID}
                          attemptID={selectedAttempt.attempt_id}
                          runID={runData?.run_id}
                          throughSequence={runData?.through_sequence}
                          recordingState={runData?.recording_state}
                          onJumpToEvent={(seq) => switchTab('events', seq)}
                        />
                      )}

                      {activeTab === 'events' && (
                        <EventsTab
                          key={`${selectedAttempt.attempt_id}:${runData?.through_sequence ?? ''}`}
                          api={api}
                          session={session}
                          taskID={taskID}
                          attemptID={selectedAttempt.attempt_id}
                          runID={runData?.run_id}
                          throughSequence={runData?.through_sequence}
                          highlightSeq={highlightSeq}
                          onPreview={(req) => previewMutation.mutate(req)}
                        />
                      )}

                      {activeTab === 'checkpoints' && (
                        <CheckpointsTab
                          api={api}
                          session={session}
                          taskID={taskID}
                          selectedCheckpointID={summary.task.selected_checkpoint_id}
                          attempts={attempts}
                          currentAttempt={selectedAttempt}
                          locateCheckpointID={locateCheckpointID}
                          onSelectAttempt={selectAttempt}
                          onPreview={(req) => previewMutation.mutate(req)}
                        />
                      )}

                      {activeTab === 'effects' && (
                        <EffectsTab
                          api={api}
                          session={session}
                          taskID={taskID}
                          currentAttemptID={selectedAttempt.attempt_id}
                          onSelectAttempt={selectAttempt}
                          onPreview={(req) => previewMutation.mutate(req)}
                        />
                      )}

                      <PreviewPanel
                        preview={previewData}
                        error={previewError}
                        loading={previewMutation.isPending}
                        onClose={() => {
                          setPreviewData(null)
                          setPreviewError(null)
                        }}
                      />
                    </Card>
                  </>
                )}
              </div>
            </div>
          )}
        </div>
      )}
    </>
  )
}
