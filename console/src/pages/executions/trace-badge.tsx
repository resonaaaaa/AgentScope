import { Copy, ExternalLink } from 'lucide-react'
import { useLocale } from '@/i18n'
import { Button, toast } from '@/components/ui'
import { buildTraceViewerURL, isValidTraceID } from '@/lib/trace-viewer'

export function TraceBadge({ traceID, label }: { traceID?: string; label: string }) {
  const { tr } = useLocale()
  if (!isValidTraceID(traceID)) {
    return (
      <span className="exec-trace-pill" aria-label={label}>
        {tr('Not recorded')}
      </span>
    )
  }
  const externalURL = buildTraceViewerURL(traceID)
  return (
    <span className="exec-trace-pill" aria-label={label}>
      <code title={traceID}>{traceID.slice(0, 12)}…</code>
      <Button
        variant="ghost"
        size="icon"
        type="button"
        aria-label={tr('Copy Trace ID')}
        onClick={async () => {
          try {
            await navigator.clipboard.writeText(traceID)
            toast(tr('Trace ID copied'))
          } catch {
            toast(tr('Copy unavailable'))
          }
        }}
      >
        <Copy />
      </Button>
      {externalURL && (
        <a
          href={externalURL}
          target="_blank"
          rel="noopener noreferrer"
          className="button ghost"
          aria-label={tr('Open Trace')}
        >
          <ExternalLink size={14} />
          {tr('Open Trace')}
        </a>
      )}
    </span>
  )
}
