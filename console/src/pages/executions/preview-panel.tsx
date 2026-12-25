import { useLocale } from '@/i18n'
import type { PreviewResponse } from '@/api/executions'
import { APIError } from '@/api/errors'
import { Alert, Button } from '@/components/ui'

export function PreviewPanel({
  preview,
  error,
  loading,
  onClose,
}: {
  preview: PreviewResponse | null
  error: unknown
  loading: boolean
  onClose: () => void
}) {
  const { tr, label } = useLocale()
  if (!loading && !preview && !error) return null
  const apiErr = error instanceof APIError ? error : null

  return (
    <div className="exec-preview-box" role="region" aria-label={tr('Preview')}>
      <div className="worker-bar">
        <strong>
          {tr('Preview')}
          {preview ? ` · ${preview.resource_type}.${preview.field}` : ''}
        </strong>
        <Button variant="ghost" type="button" onClick={onClose}>
          {tr('Close preview')}
        </Button>
      </div>
      {loading && <p>{tr('Loading…')}</p>}
      {error ? (
        <Alert>
          {apiErr ? (
            <>
              <strong>
                {apiErr.status} {apiErr.code}
              </strong>{' '}
              {label(apiErr.message)}
            </>
          ) : (
            tr('Could not load this resource.')
          )}
        </Alert>
      ) : null}
      {preview && (
        <>
          <div className="worker-bar">
            <small>
              {tr('Original size')}: {preview.original_bytes} {tr('bytes')}
            </small>
            {preview.truncated && <small>{tr('Truncated to safe UTF-8 limit')}</small>}
          </div>
          <pre>{preview.content}</pre>
        </>
      )}
    </div>
  )
}
