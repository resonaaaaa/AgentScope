import { useState } from 'react'
import { useLocale } from '@/i18n'
import type { OwnerAPI } from '@/api/tasks'
import type { ExecutionAttemptSummary, PreviewRequest } from '@/api/executions'
import {
  useCheckpointLookup,
  useEffectAccesses,
  useRunCalls,
  useRunEvents,
  useTaskCheckpoints,
  useTaskEffects,
} from '@/hooks/use-executions'
import { StatusBadge } from '@/components/common'
import { Alert, Button, Table } from '@/components/ui'
import { EmptyState, LoadingState } from '@/components/feedback'
import { Problem, Stamp } from '@/pages/tasks/shared'

export function CallsTab({
  api,
  session,
  taskID,
  attemptID,
  runID,
  throughSequence,
  recordingState,
  onJumpToEvent,
}: {
  api: OwnerAPI
  session: number
  taskID: string
  attemptID: string
  runID?: string
  throughSequence?: string
  recordingState?: string
  onJumpToEvent: (seq: string) => void
}) {
  const { tr } = useLocale()
  const [after, setAfter] = useState('')
  const [stack, setStack] = useState<string[]>([])
  const [expandedFrames, setExpandedFrames] = useState<Record<string, boolean>>({})

  const query = useRunCalls(
    api,
    session,
    taskID,
    attemptID,
    runID,
    throughSequence,
    after,
    Boolean(runID && throughSequence && recordingState !== 'budget_exceeded'),
  )

  if (recordingState === 'budget_exceeded') {
    return (
      <Alert>
        {tr('Recording exceeds the projection budget. Browse raw event pages instead.')}
      </Alert>
    )
  }
  if (!runID || !throughSequence) {
    return (
      <EmptyState
        title={tr('No calls in this recording window.')}
        description={tr('No bound Run')}
      />
    )
  }

  return (
    <div>
      <div className="worker-bar" style={{ marginBottom: '0.5rem' }}>
        <small>
          {tr('Source timeline')}: {tr('Recording sequence')} · {tr('Pinned window')}: #
          {throughSequence}
        </small>
      </div>
      <Problem error={query.error} stale={Boolean(query.data)} retry={() => void query.refetch()} />
      {query.isPending && <LoadingState />}
      {query.data &&
        (query.data.calls.length === 0 ? (
          <EmptyState
            title={tr('No calls in this recording window.')}
            description={tr('Recording sequence')}
          />
        ) : (
          <>
            <Table>
              <thead>
                <tr>
                  <th>{tr('Sequence')}</th>
                  <th>{tr('Kind')}</th>
                  <th>{tr('Status')}</th>
                  <th>{tr('Source / Declaration')}</th>
                  <th>{tr('Stream frames')}</th>
                  <th>{tr('Error code')}</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {query.data.calls.map((c) => {
                  const framesOpen = Boolean(expandedFrames[c.start_sequence])
                  return (
                    <tr key={c.start_sequence}>
                      <td className="font-mono">
                        #{c.start_sequence}
                        {c.end_sequence ? ` → #${c.end_sequence}` : ' → …'}
                      </td>
                      <td>
                        <span className="font-mono">{c.kind}</span>
                        {c.tool_name && <small> · {c.tool_name}</small>}
                      </td>
                      <td>
                        <StatusBadge status={c.status} />
                        {c.failure_stage && (
                          <div>
                            <small className="font-mono">{c.failure_stage}</small>
                          </div>
                        )}
                      </td>
                      <td className="font-mono">
                        {c.source_start_sequence ? (
                          <>
                            from #{c.source_start_sequence}
                            {c.declaration_index !== undefined ? ` [decl #${c.declaration_index}]` : ''}
                          </>
                        ) : c.declarations ? (
                          `${c.declarations} decl(s)`
                        ) : (
                          '—'
                        )}
                      </td>
                      <td>
                        {c.stream ? (
                          <div>
                            <span className="font-mono">{c.frame_count}</span>{' '}
                            {c.frame_sequences && c.frame_sequences.length > 0 && (
                              <Button
                                variant="ghost"
                                type="button"
                                onClick={() =>
                                  setExpandedFrames((prev) => ({
                                    ...prev,
                                    [c.start_sequence]: !prev[c.start_sequence],
                                  }))
                                }
                              >
                                {framesOpen ? tr('Hide frames') : tr('Show frames')}
                              </Button>
                            )}
                            {framesOpen && c.frame_sequences && (
                              <div className="font-mono" style={{ fontSize: '0.75rem' }}>
                                #{c.frame_sequences.join(', #')}
                              </div>
                            )}
                          </div>
                        ) : (
                          '—'
                        )}
                      </td>
                      <td className="font-mono">
                        {c.error_code ? `${c.error_kind ? c.error_kind + ':' : ''}${c.error_code}` : '—'}
                      </td>
                      <td>
                        <Button
                          variant="outline"
                          type="button"
                          onClick={() => onJumpToEvent(c.start_sequence)}
                        >
                          {tr('Jump to event')}
                        </Button>
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </Table>
            {(stack.length > 0 || query.data.next_after) && (
              <div className="exec-pager">
                <Button
                  variant="outline"
                  type="button"
                  disabled={stack.length === 0}
                  onClick={() => {
                    const prev = stack[stack.length - 1] ?? ''
                    setStack((s) => s.slice(0, -1))
                    setAfter(prev)
                  }}
                >
                  {tr('Previous page')}
                </Button>
                <Button
                  variant="outline"
                  type="button"
                  disabled={!query.data.next_after}
                  onClick={() => {
                    const next = query.data?.next_after
                    if (next) {
                      setStack((s) => [...s, after])
                      setAfter(next)
                    }
                  }}
                >
                  {tr('Next page')}
                </Button>
              </div>
            )}
          </>
        ))}
    </div>
  )
}

export function EventsTab({
  api,
  session,
  taskID,
  attemptID,
  runID,
  throughSequence,
  highlightSeq,
  onPreview,
}: {
  api: OwnerAPI
  session: number
  taskID: string
  attemptID: string
  runID?: string
  throughSequence?: string
  highlightSeq?: string
  onPreview: (req: PreviewRequest) => void
}) {
  const { tr } = useLocale()
  const [after, setAfter] = useState('')
  const [stack, setStack] = useState<string[]>([])

  const query = useRunEvents(
    api,
    session,
    taskID,
    attemptID,
    runID,
    throughSequence,
    after,
    Boolean(runID && throughSequence),
  )

  if (!runID || !throughSequence) {
    return (
      <EmptyState
        title={tr('No events in this recording window.')}
        description={tr('No bound Run')}
      />
    )
  }

  return (
    <div>
      <div className="worker-bar" style={{ marginBottom: '0.5rem' }}>
        <small>
          {tr('Source timeline')}: {tr('Recording sequence')} · {tr('Pinned window')}: #
          {throughSequence}
        </small>
      </div>
      <Problem error={query.error} stale={Boolean(query.data)} retry={() => void query.refetch()} />
      {query.isPending && <LoadingState />}
      {query.data &&
        (query.data.events.length === 0 ? (
          <EmptyState
            title={tr('No events in this recording window.')}
            description={tr('Recording sequence')}
          />
        ) : (
          <>
            <Table>
              <thead>
                <tr>
                  <th>{tr('Sequence')}</th>
                  <th>{tr('Event kind')}</th>
                  <th>{tr('Call start')}</th>
                  <th>{tr('Payload size')}</th>
                  <th>{tr('Created')}</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {query.data.events.map((ev) => {
                  const highlighted =
                    highlightSeq &&
                    (ev.sequence === highlightSeq || ev.call_start_sequence === highlightSeq)
                  return (
                    <tr key={ev.event_id} className={highlighted ? 'exec-row-highlight' : ''}>
                      <td className="font-mono">#{ev.sequence}</td>
                      <td className="font-mono">{ev.kind}</td>
                      <td className="font-mono">
                        {ev.call_start_sequence
                          ? `#${ev.call_start_sequence} (${ev.call_kind ?? ''})`
                          : '—'}
                      </td>
                      <td className="font-mono">
                        {ev.payload_bytes} {tr('bytes')}
                      </td>
                      <td>
                        <Stamp at={ev.at} />
                      </td>
                      <td>
                        <Button
                          variant="ghost"
                          type="button"
                          onClick={() =>
                            onPreview({
                              resource_type: 'recording_event',
                              attempt_id: attemptID,
                              sequence: ev.sequence,
                              field: 'payload',
                            })
                          }
                        >
                          {tr('Preview')}
                        </Button>
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </Table>
            {(stack.length > 0 || query.data.next_after) && (
              <div className="exec-pager">
                <Button
                  variant="outline"
                  type="button"
                  disabled={stack.length === 0}
                  onClick={() => {
                    const prev = stack[stack.length - 1] ?? ''
                    setStack((s) => s.slice(0, -1))
                    setAfter(prev)
                  }}
                >
                  {tr('Previous page')}
                </Button>
                <Button
                  variant="outline"
                  type="button"
                  disabled={!query.data.next_after}
                  onClick={() => {
                    const next = query.data?.next_after
                    if (next) {
                      setStack((s) => [...s, after])
                      setAfter(next)
                    }
                  }}
                >
                  {tr('Next page')}
                </Button>
              </div>
            )}
          </>
        ))}
    </div>
  )
}

export function CheckpointsTab({
  api,
  session,
  taskID,
  selectedCheckpointID,
  attempts,
  currentAttempt,
  locateCheckpointID,
  onSelectAttempt,
  onPreview,
}: {
  api: OwnerAPI
  session: number
  taskID: string
  selectedCheckpointID?: string
  attempts: ExecutionAttemptSummary[]
  currentAttempt?: ExecutionAttemptSummary
  locateCheckpointID?: string
  onSelectAttempt: (attemptID: string) => void
  onPreview: (req: PreviewRequest) => void
}) {
  const { tr } = useLocale()
  const [after, setAfter] = useState(0)
  const [stack, setStack] = useState<number[]>([])

  const listQuery = useTaskCheckpoints(api, session, taskID, after, true)
  const targetID = locateCheckpointID || currentAttempt?.resume_checkpoint_id || undefined
  const locatedQuery = useCheckpointLookup(api, session, taskID, targetID)

  return (
    <div className="worker-panel">
      <div className="worker-bar">
        <small>
          {tr('Source timeline')}: {tr('Checkpoint sequence')}
        </small>
        {selectedCheckpointID && (
          <small className="font-mono">
            {tr('Selected for next resume')}: {selectedCheckpointID}
          </small>
        )}
      </div>

      {targetID && (
        <Alert>
          <strong>
            {tr('Resume source')}: <code>{targetID}</code>
          </strong>
          {locatedQuery.isPending && <div>{tr('Loading…')}</div>}
          {locatedQuery.error && (
            <div>{tr('Source checkpoint unavailable (may have been cleared)')}</div>
          )}
          {locatedQuery.data && (
            <div>
              #{locatedQuery.data.sequence} · {locatedQuery.data.agent_type} v
              {locatedQuery.data.agent_version} (s{locatedQuery.data.schema_version}) ·{' '}
              <Button
                variant="ghost"
                type="button"
                onClick={() => onSelectAttempt(locatedQuery.data.attempt_id)}
              >
                {tr('Inspecting attempt')} {locatedQuery.data.attempt_id.slice(0, 8)}
              </Button>
            </div>
          )}
        </Alert>
      )}

      <Problem
        error={listQuery.error}
        stale={Boolean(listQuery.data)}
        retry={() => void listQuery.refetch()}
      />
      {listQuery.isPending && <LoadingState />}
      {listQuery.data &&
        (listQuery.data.length === 0 ? (
          <EmptyState
            title={tr('No checkpoints saved for this task.')}
            description={tr('Checkpoint sequence')}
          />
        ) : (
          <>
            <Table>
              <thead>
                <tr>
                  <th>{tr('Sequence')}</th>
                  <th>{tr('Selected checkpoint')}</th>
                  <th>{tr('Attempt')}</th>
                  <th>{tr('Agent')}</th>
                  <th>{tr('State size')}</th>
                  <th>{tr('Created')}</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {listQuery.data.map((cp) => {
                  const isCurrentProducer = currentAttempt?.attempt_id === cp.attempt_id
                  const isCurrentResume = currentAttempt?.resume_checkpoint_id === cp.checkpoint_id
                  const consumers = attempts.filter((a) => a.resume_checkpoint_id === cp.checkpoint_id)
                  return (
                    <tr
                      key={cp.checkpoint_id}
                      className={
                        isCurrentProducer || isCurrentResume ? 'exec-row-highlight' : ''
                      }
                    >
                      <td className="font-mono">#{cp.sequence}</td>
                      <td className="font-mono">
                        <div>{cp.checkpoint_id}</div>
                        {isCurrentProducer && <small>{tr('Saved by this attempt')}</small>}
                        {consumers.length > 0 && (
                          <div>
                            <small>
                              Resumed by:{' '}
                              {consumers.map((a) => (
                                <Button
                                  key={a.attempt_id}
                                  variant="ghost"
                                  type="button"
                                  onClick={() => onSelectAttempt(a.attempt_id)}
                                >
                                  #{a.attempt_number}
                                  {a.resumed_at ? ' ✓' : ''}
                                </Button>
                              ))}
                            </small>
                          </div>
                        )}
                      </td>
                      <td className="font-mono">
                        <Button
                          variant="ghost"
                          type="button"
                          onClick={() => onSelectAttempt(cp.attempt_id)}
                        >
                          {cp.attempt_id.slice(0, 8)}
                        </Button>
                      </td>
                      <td className="font-mono">
                        {cp.agent_type} v{cp.agent_version} (s{cp.schema_version})
                      </td>
                      <td className="font-mono">
                        {cp.state_bytes !== undefined
                          ? `${cp.state_bytes} ${tr('bytes')}`
                          : tr('Unknown')}
                      </td>
                      <td>
                        <Stamp at={cp.created_at} />
                      </td>
                      <td>
                        <Button
                          variant="ghost"
                          type="button"
                          onClick={() =>
                            onPreview({
                              resource_type: 'checkpoint',
                              checkpoint_id: cp.checkpoint_id,
                              field: 'state',
                            })
                          }
                        >
                          {tr('Preview state')}
                        </Button>
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </Table>
            {(stack.length > 0 || listQuery.data.length === 20) && (
              <div className="exec-pager">
                <Button
                  variant="outline"
                  type="button"
                  disabled={stack.length === 0}
                  onClick={() => {
                    const prev = stack[stack.length - 1] ?? 0
                    setStack((s) => s.slice(0, -1))
                    setAfter(prev)
                  }}
                >
                  {tr('Previous page')}
                </Button>
                <Button
                  variant="outline"
                  type="button"
                  disabled={listQuery.data.length < 20}
                  onClick={() => {
                    const last = listQuery.data?.[listQuery.data.length - 1]
                    if (last) {
                      setStack((s) => [...s, after])
                      setAfter(last.sequence)
                    }
                  }}
                >
                  {tr('Next page')}
                </Button>
              </div>
            )}
          </>
        ))}
    </div>
  )
}

export function EffectsTab({
  api,
  session,
  taskID,
  currentAttemptID,
  onSelectAttempt,
  onPreview,
}: {
  api: OwnerAPI
  session: number
  taskID: string
  currentAttemptID?: string
  onSelectAttempt: (attemptID: string) => void
  onPreview: (req: PreviewRequest) => void
}) {
  const { tr, label } = useLocale()
  const [cursor, setCursor] = useState('')
  const [stack, setStack] = useState<string[]>([])
  const [accessTarget, setAccessTarget] = useState<{ mode: 'none' | 'effect' | 'task'; effectID?: string }>({
    mode: 'none',
  })
  const [accessCursor, setAccessCursor] = useState('')
  const [accessStack, setAccessStack] = useState<string[]>([])

  const effectsQuery = useTaskEffects(api, session, taskID, cursor, true)
  const accessesQuery = useEffectAccesses(
    api,
    session,
    taskID,
    accessTarget.mode === 'effect' ? accessTarget.effectID : undefined,
    undefined,
    accessCursor,
    accessTarget.mode !== 'none',
  )

  return (
    <div className="worker-panel">
      <div className="worker-bar">
        <small>
          {tr(
            'Access history is recorded per committed request and does not prove external execution count.',
          )}
        </small>
        <Button
          variant="outline"
          type="button"
          onClick={() => {
            setAccessTarget({ mode: 'task' })
            setAccessCursor('')
            setAccessStack([])
          }}
        >
          {tr('All task accesses (incl. misses)')}
        </Button>
      </div>
      {effectsQuery.data && (
        <small>
          {tr('Access history collected since')}:{' '}
          <Stamp at={effectsQuery.data.access_history_started_at} />
        </small>
      )}

      <Problem
        error={effectsQuery.error}
        stale={Boolean(effectsQuery.data)}
        retry={() => void effectsQuery.refetch()}
      />
      {effectsQuery.isPending && <LoadingState />}
      {effectsQuery.data &&
        (effectsQuery.data.effects.length === 0 ? (
          <EmptyState
            title={tr('No effects recorded for this task.')}
            description={tr('Effect Journal')}
          />
        ) : (
          <>
            <Table>
              <thead>
                <tr>
                  <th>{tr('Effect ID')}</th>
                  <th>{tr('Business key preview')}</th>
                  <th>{tr('First writer attempt')}</th>
                  <th>{tr('Status')}</th>
                  <th>{tr('Output size')}</th>
                  <th>{tr('Created')}</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {effectsQuery.data.effects.map((eff) => (
                  <tr
                    key={eff.effect_id}
                    className={eff.attempt_id === currentAttemptID ? 'exec-row-highlight' : ''}
                  >
                    <td className="font-mono">{eff.effect_id.slice(0, 12)}…</td>
                    <td className="font-mono">{eff.business_key_preview}</td>
                    <td className="font-mono">
                      <Button
                        variant="ghost"
                        type="button"
                        onClick={() => onSelectAttempt(eff.attempt_id)}
                      >
                        {eff.attempt_id.slice(0, 8)}
                      </Button>
                    </td>
                    <td>
                      <StatusBadge status={tr('Recorded')} />
                    </td>
                    <td className="font-mono">
                      {eff.output_bytes} {tr('bytes')}
                    </td>
                    <td>
                      <Stamp at={eff.created_at} />
                    </td>
                    <td>
                      <div className="cluster">
                        <Button
                          variant="outline"
                          type="button"
                          onClick={() => {
                            setAccessTarget({ mode: 'effect', effectID: eff.effect_id })
                            setAccessCursor('')
                            setAccessStack([])
                          }}
                        >
                          {tr('View accesses')}
                        </Button>
                        <Button
                          variant="ghost"
                          type="button"
                          onClick={() =>
                            onPreview({
                              resource_type: 'effect',
                              effect_id: eff.effect_id,
                              field: 'business_key',
                            })
                          }
                        >
                          {tr('Preview business key')}
                        </Button>
                        <Button
                          variant="ghost"
                          type="button"
                          onClick={() =>
                            onPreview({
                              resource_type: 'effect',
                              effect_id: eff.effect_id,
                              field: 'output',
                            })
                          }
                        >
                          {tr('Preview output')}
                        </Button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </Table>
            {(stack.length > 0 || effectsQuery.data.next_cursor) && (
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
                  disabled={!effectsQuery.data.next_cursor}
                  onClick={() => {
                    const next = effectsQuery.data?.next_cursor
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

      {accessTarget.mode !== 'none' && (
        <div>
          <h4>
            {accessTarget.mode === 'effect'
              ? `${tr('View accesses')} · ${accessTarget.effectID}`
              : tr('All task accesses (incl. misses)')}
          </h4>
          <Problem
            error={accessesQuery.error}
            stale={Boolean(accessesQuery.data)}
            retry={() => void accessesQuery.refetch()}
          />
          {accessesQuery.isPending && <LoadingState />}
          {accessesQuery.data &&
            (accessesQuery.data.accesses.length === 0 ? (
              <EmptyState
                title={tr('No effect accesses recorded after collection start.')}
                description={tr('Effect Journal')}
              />
            ) : (
              <>
                <Table>
                  <thead>
                    <tr>
                      <th>{tr('Access #')}</th>
                      <th>{tr('Attempt')}</th>
                      <th>{tr('Action')}</th>
                      <th>{tr('Outcome')}</th>
                      <th>{tr('Effect ID')}</th>
                      <th>{tr('Created')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {accessesQuery.data.accesses.map((acc) => (
                      <tr
                        key={acc.access_seq}
                        className={acc.attempt_id === currentAttemptID ? 'exec-row-highlight' : ''}
                      >
                        <td className="font-mono">#{acc.access_seq}</td>
                        <td className="font-mono">
                          <Button
                            variant="ghost"
                            type="button"
                            onClick={() => onSelectAttempt(acc.attempt_id)}
                          >
                            {acc.attempt_id.slice(0, 8)}
                          </Button>
                        </td>
                        <td className="font-mono">{acc.action}</td>
                        <td>
                          <StatusBadge status={label(acc.outcome)} />
                        </td>
                        <td className="font-mono">{acc.effect_id ? `${acc.effect_id.slice(0, 12)}…` : '—'}</td>
                        <td>
                          <Stamp at={acc.created_at} />
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </Table>
                {(accessStack.length > 0 || accessesQuery.data.next_cursor) && (
                  <div className="exec-pager">
                    <Button
                      variant="outline"
                      type="button"
                      disabled={accessStack.length === 0}
                      onClick={() => {
                        const prev = accessStack[accessStack.length - 1] ?? ''
                        setAccessStack((s) => s.slice(0, -1))
                        setAccessCursor(prev)
                      }}
                    >
                      {tr('Previous page')}
                    </Button>
                    <Button
                      variant="outline"
                      type="button"
                      disabled={!accessesQuery.data.next_cursor}
                      onClick={() => {
                        const next = accessesQuery.data?.next_cursor
                        if (next) {
                          setAccessStack((s) => [...s, accessCursor])
                          setAccessCursor(next)
                        }
                      }}
                    >
                      {tr('Next page')}
                    </Button>
                  </div>
                )}
              </>
            ))}
        </div>
      )}
    </div>
  )
}
