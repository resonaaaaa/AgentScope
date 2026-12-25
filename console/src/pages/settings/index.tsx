import { useLocale } from '@/i18n'
import { useRef, useState } from 'react'
import { Cable, LockKeyhole, Unplug, RefreshCw, Globe2, Languages } from 'lucide-react'
import { useConnection } from '@/app/connection'
import { effectiveTarget, normalizeAddress, resolveTarget } from '@/app/connection/address'
import { PageHeader, StatusBadge } from '@/components/common'
import {
  Alert,
  Card,
  Button,
  Input,
  Select,
  Separator,
  toast,
  Dialog,
  DialogContent,
} from '@/components/ui'
import { formatTime } from '@/lib/format'
import './settings.css'

export function Component() {
  const { tr, label, locale, setLocale, persistent } = useLocale()
  const c = useConnection()
  const [address, setAddress] = useState(c.address)
  const [prompt, setPrompt] = useState(false)
  const [message, setMessage] = useState('')
  const [adminMessage, setAdminMessage] = useState('')
  const password = useRef<HTMLInputElement>(null)
  const adminPassword = useRef<HTMLInputElement>(null)
  const addressInput = useRef<HTMLInputElement>(null)
  const busy = c.status === 'Connecting'
  const adminBusy = c.admin.status === 'Connecting'
  const dirty = normalizeAddress(address) !== c.address
  const draft = resolveTarget(address)
  function save() {
    if (!draft) return
    const persisted = c.save(draft.address)
    setAddress(draft.address)
    setMessage('')
    setAdminMessage('')
    setPrompt(false)
    toast(
      persisted
        ? tr('Runtime address saved')
        : tr('Storage unavailable. Address applied for this visit.'),
    )
  }
  function disconnect() {
    if (password.current) password.current.value = ''
    if (adminPassword.current) adminPassword.current.value = ''
    setMessage('')
    setAdminMessage('')
    c.disconnect()
  }
  function disconnectAdmin() {
    if (adminPassword.current) adminPassword.current.value = ''
    setAdminMessage('')
    c.disconnectAdmin()
  }
  return (
    <>
      <PageHeader
        title={tr('Settings')}
        description={tr('Configure the Runtime endpoint and verify your Owner access.')}
      />
      <Card className="settings-panel language-setting">
        <div>
          <label htmlFor="language">
            <Languages aria-hidden />
            {tr('Language')}
          </label>
          <p id="language-hint" aria-live="polite">
            {persistent
              ? tr('Applies immediately in this browser.')
              : tr('Storage unavailable. Language applied for this visit.')}
          </p>
        </div>
        <Select
          id="language"
          aria-describedby="language-hint"
          value={locale}
          onChange={(e) => setLocale(e.target.value === 'zh-CN' ? 'zh-CN' : 'en')}
        >
          <option lang="en" value="en">
            English
          </option>
          <option lang="zh-CN" value="zh-CN">
            简体中文
          </option>
        </Select>
      </Card>
      <div className="settings-grid">
        <Card className="settings-panel">
          <h2>
            <Globe2 />
            {tr('Runtime address')}
          </h2>
          <form
            onSubmit={(e) => {
              e.preventDefault()
              if (draft?.mode === 'Direct') setPrompt(true)
              else save()
            }}
          >
            <label htmlFor="address">{tr('Service URL')}</label>
            <div className="address-row">
              <Input
                id="address"
                ref={addressInput}
                value={address}
                autoComplete="off"
                spellCheck={false}
                onChange={(e) => setAddress(e.target.value)}
                aria-invalid={!draft}
                aria-describedby="address-hint"
              />
              <Button variant="outline" disabled={!dirty || !draft} type="submit">
                {tr('Save address')}
              </Button>
            </div>
            <p id="address-hint" className={!draft ? 'invalid' : ''}>
              {!draft
                ? tr(
                    'Use an HTTPS origin or local HTTP. Omit paths, credentials, queries and fragments.',
                  )
                : dirty
                  ? tr('Save this address before testing. Changing the endpoint clears the token.')
                  : tr('Enter the service root without /v1. Only the address is saved.')}
            </p>
          </form>
          <Separator />
          <h2>
            <LockKeyhole />
            {tr('Owner credentials')}
          </h2>
          <form
            onSubmit={(e) => {
              e.preventDefault()
              const value = password.current?.value
              if (!value && !c.canRetry) {
                setMessage('Enter an Owner token to test the connection.')
                return
              }
              if (value && !/^[\x21-\x7e]+$/.test(value)) {
                setMessage('Check the token for spaces or unsupported characters.')
                return
              }
              if (busy || dirty) return
              setMessage('')
              if (password.current) password.current.value = ''
              void c.test(value || undefined)
            }}
          >
            <label htmlFor="owner">{tr('Owner token')}</label>
            <Input
              type="password"
              id="owner"
              ref={password}
              key={c.session}
              disabled={dirty || busy}
              autoComplete="off"
              spellCheck={false}
              placeholder={
                c.canRetry
                  ? tr('Token in memory · enter a new one to switch Owner')
                  : tr('Enter Owner token')
              }
              aria-describedby="token-hint"
              onChange={() => setMessage('')}
            />
            <p id="token-hint">
              {tr('Kept in memory only. Refreshing or disconnecting clears your token.')}
            </p>
            {message && (
              <p role="alert" className="invalid">
                {label(message)}
              </p>
            )}
            <div className="actions">
              <Button type="submit" busy={busy} disabled={dirty}>
                {!busy && (c.status === 'Unavailable' ? <RefreshCw /> : <Cable />)}
                {busy
                  ? tr('Testing…')
                  : c.status === 'Unavailable'
                    ? tr('Retry')
                    : tr('Test connection')}
              </Button>
              <Button variant="outline" onClick={disconnect}>
                <Unplug />
                {busy ? tr('Cancel') : tr('Disconnect')}
              </Button>
            </div>
          </form>
          {c.error && (
            <Alert>
              <strong>
                {c.error.status || ''} {c.error.code}
              </strong>
              <div>{label(c.error.message)}</div>
            </Alert>
          )}
          <Separator />
          <h2>
            <LockKeyhole />
            {tr('Operator credentials')}
          </h2>
          <form
            onSubmit={(e) => {
              e.preventDefault()
              const value = adminPassword.current?.value
              if (!value && !c.admin.canRetry) {
                setAdminMessage('Enter an Operator token to connect Worker management.')
                return
              }
              if (value && !/^[\x21-\x7e]+$/.test(value)) {
                setAdminMessage('Check the token for spaces or unsupported characters.')
                return
              }
              if (adminBusy || dirty) return
              setAdminMessage('')
              if (adminPassword.current) adminPassword.current.value = ''
              void c.testAdmin(value || undefined)
            }}
          >
            <label htmlFor="operator">{tr('Operator token')}</label>
            <Input
              type="password"
              id="operator"
              ref={adminPassword}
              key={`admin-${c.admin.session}`}
              disabled={dirty || adminBusy}
              autoComplete="off"
              spellCheck={false}
              placeholder={
                c.admin.canRetry
                  ? tr('Token in memory · enter a new one to switch Operator')
                  : tr('Enter Operator token')
              }
              aria-describedby="admin-token-hint"
              onChange={() => setAdminMessage('')}
            />
            <p id="admin-token-hint">
              {tr('Kept in memory only. Refreshing or disconnecting clears your token.')}
            </p>
            {adminMessage && (
              <p role="alert" className="invalid">
                {label(adminMessage)}
              </p>
            )}
            <div className="actions">
              <Button type="submit" busy={adminBusy} disabled={dirty}>
                {!adminBusy && (c.admin.status === 'Unavailable' ? <RefreshCw /> : <Cable />)}
                {adminBusy
                  ? tr('Testing…')
                  : c.admin.status === 'Unavailable'
                    ? tr('Retry')
                    : tr('Connect admin')}
              </Button>
              <Button variant="outline" type="button" onClick={disconnectAdmin}>
                <Unplug />
                {adminBusy ? tr('Cancel') : tr('Disconnect admin')}
              </Button>
            </div>
          </form>
          {c.admin.error && (
            <Alert>
              <strong>
                {c.admin.error.status || ''} {c.admin.error.code}
              </strong>
              <div>
                {c.admin.error.status === 404 && c.admin.error.code === 'not_found'
                  ? tr('Worker management is not enabled on this Runtime.')
                  : label(c.admin.error.message)}
              </div>
            </Alert>
          )}
        </Card>
        <Card className="settings-panel details">
          <h2>{tr('Connection details')}</h2>
          <div role="status" aria-live="polite">
            <StatusBadge status={c.status} />
          </div>
          <Separator />
          <dl>
            <dt>{tr('Request mode')}</dt>
            <dd>{label(c.mode)}</dd>
            <dt>{tr('Effective target')}</dt>
            <dd>
              <code>{effectiveTarget(c)}</code>
            </dd>
            <dt>{tr('Last verified')}</dt>
            <dd>{c.verifiedAt ? formatTime(c.verifiedAt, locale) : tr('Not verified')}</dd>
            {c.requestID && (
              <>
                <dt>{tr('Request ID')}</dt>
                <dd>
                  <code>{c.requestID}</code>
                </dd>
              </>
            )}
          </dl>
          <Separator />
          <h2>{tr('Worker management status')}</h2>
          <div data-testid="admin-status" aria-live="polite">
            <StatusBadge
              status={
                c.admin.status === 'Connected'
                  ? 'Admin connected'
                  : c.admin.status === 'Connecting'
                    ? 'Admin connecting'
                    : c.admin.status === 'Unauthorized'
                      ? 'Admin unauthorized'
                      : c.admin.status === 'Unavailable'
                        ? 'Admin unavailable'
                        : 'Admin disconnected'
              }
            />
          </div>
          <dl>
            <dt>{tr('Permissions')}</dt>
            <dd>
              {c.admin.permissions.length ? (
                <code>{c.admin.permissions.join(', ')}</code>
              ) : (
                tr('None')
              )}
            </dd>
            <dt>{tr('Last verified')}</dt>
            <dd>
              {c.admin.verifiedAt ? formatTime(c.admin.verifiedAt, locale) : tr('Not verified')}
            </dd>
            {c.admin.requestID && (
              <>
                <dt>{tr('Request ID')}</dt>
                <dd>
                  <code>{c.admin.requestID}</code>
                </dd>
              </>
            )}
          </dl>
          <p>
            {tr('Each test makes one read-only request. Connection status reflects the last test.')}
          </p>
        </Card>
      </div>
      <Dialog.Root open={prompt} onOpenChange={setPrompt}>
        <DialogContent
          onCloseAutoFocus={(event) => {
            event.preventDefault()
            addressInput.current?.focus()
          }}
        >
          <Dialog.Title>{tr('Use a direct connection?')}</Dialog.Title>
          <Dialog.Description className="my-4">
            {tr('Future tests will send your Owner token directly to')}{' '}
            <strong>{draft?.address}</strong>
            {tr('. Only continue if you trust this service and its cross-origin policy.')}
          </Dialog.Description>
          <div className="actions">
            <Button onClick={save}>{tr('Confirm address')}</Button>
            <Dialog.Close asChild>
              <Button variant="outline">{tr('Cancel')}</Button>
            </Dialog.Close>
          </div>
        </DialogContent>
      </Dialog.Root>
    </>
  )
}
