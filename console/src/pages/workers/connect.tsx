import { useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { Cable, LockKeyhole, RefreshCw } from 'lucide-react'
import { useLocale } from '@/i18n'
import { useAdminConnection } from '@/app/connection'
import { Alert, Button, Card, Input } from '@/components/ui'
import { EmptyState } from '@/components/feedback'

export function AdminConnectCard() {
  const { tr, label } = useLocale()
  const admin = useAdminConnection()
  const inputRef = useRef<HTMLInputElement>(null)
  const [validation, setValidation] = useState('')
  const busy = admin.status === 'Connecting'

  const disabledOnServer =
    admin.error?.status === 404 && admin.error?.code === 'not_found'

  return (
    <Card>
      <EmptyState
        icon={LockKeyhole}
        title={tr('Connect Worker management')}
        description={tr(
          'Provide an Operator token with workers:read permission. Owner credentials are not required.',
        )}
      >
        <form
          className="worker-connect-form"
          onSubmit={(e) => {
            e.preventDefault()
            const val = inputRef.current?.value
            if (!val && !admin.canRetry) {
              setValidation('Enter an Operator token to connect Worker management.')
              return
            }
            if (val && !/^[\x21-\x7e]+$/.test(val)) {
              setValidation('Check the token for spaces or unsupported characters.')
              return
            }
            if (busy) return
            setValidation('')
            if (inputRef.current) inputRef.current.value = ''
            void admin.test(val || undefined)
          }}
        >
          <label htmlFor="workers-operator-token">{tr('Operator token')}</label>
          <Input
            id="workers-operator-token"
            type="password"
            ref={inputRef}
            key={`workers-connect-${admin.session}`}
            disabled={busy}
            autoComplete="off"
            spellCheck={false}
            placeholder={tr('Enter Operator token')}
            onChange={() => setValidation('')}
          />
          {validation && (
            <p role="alert" className="invalid">
              {label(validation)}
            </p>
          )}
          <div className="actions">
            <Button type="submit" busy={busy}>
              {!busy && (admin.status === 'Unavailable' ? <RefreshCw /> : <Cable />)}
              {busy
                ? tr('Testing…')
                : admin.status === 'Unavailable'
                  ? tr('Retry')
                  : tr('Connect admin')}
            </Button>
            <Link to="/settings" className="button outline-btn">
              {tr('Open settings')}
            </Link>
          </div>
          {admin.error && (
            <Alert>
              <strong>
                {admin.error.status || ''} {admin.error.code}
              </strong>
              <div>
                {disabledOnServer
                  ? tr('Worker management is not enabled on this Runtime.')
                  : label(admin.error.message)}
              </div>
            </Alert>
          )}
        </form>
      </EmptyState>
    </Card>
  )
}
