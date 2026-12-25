import { useState } from 'react'
import { Link } from 'react-router-dom'
import { Copy, ExternalLink } from 'lucide-react'
import { useLocale } from '@/i18n'
import { useConnection } from '@/app/connection'
import { useExecutionSummary } from '@/hooks/use-executions'
import { buildTraceViewerURL, getConfiguredTraceViewerTemplate, isValidTraceID } from '@/lib/trace-viewer'
import { Alert, Button, Card, Input, Separator, toast } from '@/components/ui'
import { LoadingState } from '@/components/feedback'
import { Problem } from '@/pages/tasks/shared'
import { TraceBadge } from '@/pages/executions/trace-badge'

export function TraceLookupSection({
  taskIDFromQuery,
  attemptIDFromQuery,
}: {
  taskIDFromQuery?: string
  attemptIDFromQuery?: string
}) {
  const { tr } = useLocale()
  const owner = useConnection()
  const [traceInput, setTraceInput] = useState('')
  const normalized = traceInput.trim().toLowerCase()
  const validInput = isValidTraceID(normalized)
  const viewerConfigured = Boolean(getConfiguredTraceViewerTemplate())
  const directURL = validInput ? buildTraceViewerURL(normalized) : null

  return (
    <Card className="obs-stack">
      <div>
        <h2>{tr('Trace lookup')}</h2>
        <small>
          {tr(
            'If no spans appear in the external viewer, check OTel sampling, export health, and retention.',
          )}
        </small>
      </div>

      <form
        className="obs-trace-form"
        onSubmit={(e) => {
          e.preventDefault()
          if (directURL) window.open(directURL, '_blank', 'noopener,noreferrer')
        }}
      >
        <label>
          {tr('Trace ID')}
          <Input
            aria-label={tr('Trace ID')}
            placeholder={tr('Enter 32-hex W3C Trace ID')}
            value={traceInput}
            autoComplete="off"
            spellCheck={false}
            onChange={(e) => setTraceInput(e.target.value)}
          />
        </label>
        <Button
          variant="outline"
          type="button"
          disabled={!validInput}
          onClick={async () => {
            if (!validInput) return
            try {
              await navigator.clipboard.writeText(normalized)
              toast(tr('Trace ID copied'))
            } catch {
              toast(tr('Copy unavailable'))
            }
          }}
        >
          <Copy />
          {tr('Copy Trace ID')}
        </Button>
        {directURL && (
          <a
            href={directURL}
            target="_blank"
            rel="noopener noreferrer"
            className="button primary"
          >
            <ExternalLink size={15} />
            {tr('Open Trace')}
          </a>
        )}
      </form>

      {normalized.length > 0 && !validInput && (
        <p role="alert" className="invalid">
          {tr('Invalid Trace ID · expected 32 lowercase hex characters (non-zero)')}
        </p>
      )}

      {!viewerConfigured && (
        <small>
          {tr('External trace viewer not configured; you can still copy the Trace ID.')}
        </small>
      )}

      {taskIDFromQuery && (
        <>
          <Separator />
          <h3>{tr('Execution trace context')}</h3>
          {owner.api ? (
            <OwnerTraceContext
              api={owner.api}
              session={owner.session}
              taskID={taskIDFromQuery}
              attemptID={attemptIDFromQuery}
            />
          ) : (
            <Alert>
              {tr('Connect an Owner session in Settings to inspect Task/Attempt entity bindings.')}{' '}
              <Link to="/settings">{tr('Open settings')}</Link>
            </Alert>
          )}
        </>
      )}
    </Card>
  )
}

function OwnerTraceContext({
  api,
  session,
  taskID,
  attemptID,
}: {
  api: NonNullable<ReturnType<typeof useConnection>['api']>
  session: number
  taskID: string
  attemptID?: string
}) {
  const { tr } = useLocale()
  const execQuery = useExecutionSummary(api, session, taskID)
  const data = execQuery.data
  const attempt = attemptID
    ? data?.attempts.find((a) => a.attempt_id === attemptID)
    : data?.attempts[data.attempts.length - 1]

  return (
    <div className="obs-stack">
      <Problem error={execQuery.error} stale={Boolean(data)} retry={() => void execQuery.refetch()} />
      {execQuery.isPending && <LoadingState />}
      {data && (
        <dl className="exec-meta-grid">
          <div>
            <dt>{tr('Task ID')}</dt>
            <dd className="font-mono">
              <Link to={`/executions/${encodeURIComponent(taskID)}`}>{taskID}</Link>
            </dd>
          </div>
          <div>
            <dt>{tr('Task Trace')}</dt>
            <dd>
              <TraceBadge traceID={data.task.trace_id} label={tr('Task Trace')} />
            </dd>
          </div>
          {attempt && (
            <>
              <div>
                <dt>{tr('Attempt')}</dt>
                <dd className="font-mono">
                  #{attempt.attempt_number} ({attempt.attempt_id.slice(0, 8)})
                </dd>
              </div>
              <div>
                <dt>{tr('Run ID')}</dt>
                <dd className="font-mono">
                  {attempt.run_id ? (
                    <>
                      {attempt.run_id}
                      <div>
                        <small>{tr('Run inherits Attempt Trace (no separate Run Trace ID)')}</small>
                      </div>
                    </>
                  ) : (
                    tr('No bound Run')
                  )}
                </dd>
              </div>
              <div>
                <dt>{tr('Attempt Trace')}</dt>
                <dd>
                  <TraceBadge traceID={attempt.trace_id} label={tr('Attempt Trace')} />
                </dd>
              </div>
            </>
          )}
        </dl>
      )}
    </div>
  )
}
