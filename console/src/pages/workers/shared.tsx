import { useLocale } from '@/i18n'
import { Copy } from 'lucide-react'
import { Alert, Button, toast } from '@/components/ui'
import { APIError } from '@/api/errors'
import { formatTime } from '@/lib/format'
import type { WorkerCapability } from '@/api/workers'
import './workers.css'

export function WorkerStamp({ at }: { at?: string }) {
  const { locale } = useLocale()
  return at ? (
    <time title={at} dateTime={at}>
      {formatTime(new Date(at), locale)}
    </time>
  ) : (
    <>—</>
  )
}

export function CopyValue({ value, ariaLabel }: { value: string; ariaLabel: string }) {
  const { tr } = useLocale()
  return (
    <Button
      variant="ghost"
      size="icon"
      type="button"
      aria-label={ariaLabel}
      onClick={async (e) => {
        e.stopPropagation()
        try {
          await navigator.clipboard.writeText(value)
          toast(tr('ID copied'))
        } catch {
          toast(tr('Copy unavailable'))
        }
      }}
    >
      <Copy />
    </Button>
  )
}

export function CapabilityList({ capabilities }: { capabilities: WorkerCapability[] }) {
  if (!capabilities.length) return <>—</>
  return (
    <div className="worker-caps">
      {capabilities.map((c) => {
        const key = `${c.agent_type}@${c.agent_version}#${c.schema_version}`
        return (
          <span key={key} className="worker-cap-pill" title={key}>
            {c.agent_type} v{c.agent_version} (s{c.schema_version})
          </span>
        )
      })}
    </div>
  )
}

export function AdminProblem({
  error,
  retry,
  stale,
  sampledAt,
}: {
  error: unknown
  retry?: () => void
  stale?: boolean
  sampledAt?: string
}) {
  const { tr, label } = useLocale()
  if (!error) return null
  const api = error instanceof APIError ? error : null
  const text =
    api?.status === 404 && api.code === 'not_found'
      ? tr('Worker management is not enabled on this Runtime.')
      : api?.status === 403
        ? tr('This Operator token does not have permission to view workers.')
        : api
          ? label(api.message)
          : tr('Could not load this resource.')
  return (
    <Alert>
      {stale ? tr('Stale data · ') : ''}
      {text}
      {sampledAt && (
        <>
          {' · '}
          {tr('Sampled at')} <WorkerStamp at={sampledAt} />
        </>
      )}{' '}
      {api?.requestID && (
        <code>
          {tr('Request')} {api.requestID}
        </code>
      )}{' '}
      {retry && (
        <Button variant="outline" type="button" onClick={retry}>
          {tr('Retry')}
        </Button>
      )}
    </Alert>
  )
}
