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
  const password = useRef<HTMLInputElement>(null)
  const addressInput = useRef<HTMLInputElement>(null)
  const busy = c.status === 'Connecting'
  const dirty = normalizeAddress(address) !== c.address
  const draft = resolveTarget(address)
  function save() {
    if (!draft) return
    const persisted = c.save(draft.address)
    setAddress(draft.address)
    setMessage('')
    setPrompt(false)
    toast(
      persisted
        ? tr('Runtime address saved')
        : tr('Storage unavailable. Address applied for this visit.'),
    )
  }
  function disconnect() {
    if (password.current) password.current.value = ''
    setMessage('')
    c.disconnect()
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
