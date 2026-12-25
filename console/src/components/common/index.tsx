import { useLocale } from '@/i18n'
import type { ReactNode } from 'react'
import { Badge } from '@/components/ui'
export function PageHeader({
  title,
  description,
  action,
}: {
  title: string
  description: string
  action?: ReactNode
}) {
  return (
    <header className="page-header">
      <div className="min-w-0">
        <h1>{title}</h1>
        <p>{description}</p>
      </div>
      {action}
    </header>
  )
}
const tones: Record<string, string> = {
  connected: 'success',
  'admin connected': 'success',
  succeeded: 'success',
  active: 'success',
  healthy: 'success',
  ok: 'success',
  connecting: 'running',
  'admin connecting': 'running',
  running: 'running',
  leased: 'running',
  initializing: 'running',
  unavailable: 'failed',
  'admin unavailable': 'failed',
  unauthorized: 'failed',
  'admin unauthorized': 'failed',
  failed: 'failed',
  unhealthy: 'failed',
  stalled: 'failed',
  offline: 'failed',
  lost: 'failed',
  expired: 'failed',
  waiting: 'waiting',
  pending: 'waiting',
  draining: 'waiting',
  degraded: 'waiting',
  stale: 'waiting',
}
export function StatusBadge({ status }: { status: string }) {
  const { label, tr } = useLocale()
  const tone = tones[status.toLowerCase()] ?? 'neutral'
  return (
    <Badge data-tone={tone}>
      <span className="dot" aria-hidden />
      {label(status) || tr('Unknown')}
    </Badge>
  )
}
