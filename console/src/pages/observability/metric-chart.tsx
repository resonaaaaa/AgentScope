import { useLocale } from '@/i18n'
import type { MetricSeries } from '@/api/observability'
import { StatusBadge } from '@/components/common'
import { Stamp } from '@/pages/tasks/shared'

function formatMetricValue(value: number, unit: string): string {
  if (unit === 'ratio') return `${(value * 100).toFixed(1)}%`
  if (unit === 's') return `${value.toFixed(3)}s`
  if (Number.isInteger(value)) return `${value} ${unit}`.trim()
  return `${value.toFixed(2)} ${unit}`.trim()
}

function buildSegmentedPath(points: MetricSeries['points']): string {
  const numeric = points.map((p) => p.value).filter((v): v is number => v !== null)
  if (numeric.length === 0) return ''
  const minVal = Math.min(...numeric)
  const maxVal = Math.max(...numeric)
  const span = maxVal - minVal || 1
  const width = 300
  const height = 96
  const padY = 8
  const n = Math.max(points.length - 1, 1)

  const segments: string[] = []
  let penDown = false
  points.forEach((pt, idx) => {
    if (pt.value === null) {
      penDown = false
      return
    }
    const x = (idx / n) * width
    const y = height - padY - ((pt.value - minVal) / span) * (height - padY * 2)
    segments.push(`${penDown ? 'L' : 'M'}${x.toFixed(1)},${y.toFixed(1)}`)
    penDown = true
  })
  return segments.join(' ')
}

export function MetricChartCard({ series }: { series: MetricSeries }) {
  const { tr } = useLocale()
  const validValues = series.points.map((p) => p.value).filter((v): v is number => v !== null)
  const latest = validValues.length > 0 ? validValues[validValues.length - 1] : undefined
  const pathD = buildSegmentedPath(series.points)

  return (
    <div className="obs-chart-card">
      <div className="worker-bar">
        <strong className="font-mono">{series.name}</strong>
        <StatusBadge status={series.status} />
      </div>
      <div className="obs-chart-value">
        {latest !== undefined
          ? formatMetricValue(latest, series.unit)
          : series.status === 'error'
            ? tr('Series unavailable')
            : tr('No samples in this window')}
      </div>
      {pathD ? (
        <svg
          className="obs-chart-svg"
          viewBox="0 0 300 96"
          preserveAspectRatio="none"
          role="img"
          aria-label={series.name}
        >
          <path d={pathD} />
        </svg>
      ) : (
        <div className="obs-chart-svg" style={{ display: 'grid', placeItems: 'center' }}>
          <small>
            {series.status === 'error' ? tr('Series unavailable') : tr('No samples in this window')}
          </small>
        </div>
      )}
      <div className="worker-bar">
        <small>{series.unit || '—'}</small>
        <small>
          {series.status === 'stale' ? (
            <>
              {tr('Historical samples exist, but ingestion is stale.')}
              {series.sampled_at && (
                <>
                  {' · '}
                  <Stamp at={series.sampled_at} />
                </>
              )}
            </>
          ) : series.sampled_at ? (
            <>
              {tr('Sampled at')} <Stamp at={series.sampled_at} />
            </>
          ) : (
            series.reason_code || '—'
          )}
        </small>
      </div>
    </div>
  )
}
