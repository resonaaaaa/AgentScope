import { useRef, useState } from 'react'
import { Cable, LockKeyhole, Unplug, RefreshCw, Globe2 } from 'lucide-react'
import { useConnection } from '@/app/connection'
import { effectiveTarget, normalizeAddress, resolveTarget } from '@/app/connection/address'
import { PageHeader, StatusBadge } from '@/components/common'
import {
  Alert,
  Card,
  Button,
  Input,
  Separator,
  toast,
  Dialog,
  DialogContent,
} from '@/components/ui'
import { formatTime } from '@/lib/format'
import './settings.css'

export function Component() {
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
      persisted ? 'Runtime address saved' : 'Storage unavailable. Address applied for this visit.',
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
        title="Settings"
        description="Configure the Runtime endpoint and verify your Owner access."
      />
      <div className="settings-grid">
        <Card className="settings-panel">
          <h2>
            <Globe2 />
            Runtime address
          </h2>
          <form
            onSubmit={(e) => {
              e.preventDefault()
              if (draft?.mode === 'Direct') setPrompt(true)
              else save()
            }}
          >
            <label htmlFor="address">Service URL</label>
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
                Save address
              </Button>
            </div>
            <p id="address-hint" className={!draft ? 'invalid' : ''}>
              {!draft
                ? 'Use an HTTPS origin or local HTTP. Omit paths, credentials, queries and fragments.'
                : dirty
                  ? 'Save this address before testing. Changing the endpoint clears the token.'
                  : 'Enter the service root without /v1. Only the address is saved.'}
            </p>
          </form>
          <Separator />
          <h2>
            <LockKeyhole />
            Owner credentials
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
            <label htmlFor="owner">Owner token</label>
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
                  ? 'Token in memory · enter a new one to switch Owner'
                  : 'Enter Owner token'
              }
              aria-describedby="token-hint"
              onChange={() => setMessage('')}
            />
            <p id="token-hint">
              Kept in memory only. Refreshing or disconnecting clears your token.
            </p>
            {message && (
              <p role="alert" className="invalid">
                {message}
              </p>
            )}
            <div className="actions">
              <Button type="submit" busy={busy} disabled={dirty}>
                {!busy && (c.status === 'Unavailable' ? <RefreshCw /> : <Cable />)}
                {busy ? 'Testing…' : c.status === 'Unavailable' ? 'Retry' : 'Test connection'}
              </Button>
              <Button variant="outline" onClick={disconnect}>
                <Unplug />
                {busy ? 'Cancel' : 'Disconnect'}
              </Button>
            </div>
          </form>
          {c.error && (
            <Alert>
              <strong>
                {c.error.status || ''} {c.error.code}
              </strong>
              <div>{c.error.message}</div>
            </Alert>
          )}
        </Card>
        <Card className="settings-panel details">
          <h2>Connection details</h2>
          <div role="status" aria-live="polite">
            <StatusBadge status={c.status} />
          </div>
          <Separator />
          <dl>
            <dt>Request mode</dt>
            <dd>{c.mode}</dd>
            <dt>Effective target</dt>
            <dd>
              <code>{effectiveTarget(c)}</code>
            </dd>
            <dt>Last verified</dt>
            <dd>{c.verifiedAt ? formatTime(c.verifiedAt) : 'Not verified'}</dd>
            {c.requestID && (
              <>
                <dt>Request ID</dt>
                <dd>
                  <code>{c.requestID}</code>
                </dd>
              </>
            )}
          </dl>
          <p>Each test makes one read-only request. Connection status reflects the last test.</p>
        </Card>
      </div>
      <Dialog.Root open={prompt} onOpenChange={setPrompt}>
        <DialogContent
          onCloseAutoFocus={(event) => {
            event.preventDefault()
            addressInput.current?.focus()
          }}
        >
          <Dialog.Title>Use a direct connection?</Dialog.Title>
          <Dialog.Description className="my-4">
            Future tests will send your Owner token directly to <strong>{draft?.address}</strong>.
            Only continue if you trust this service and its cross-origin policy.
          </Dialog.Description>
          <div className="actions">
            <Button onClick={save}>Confirm address</Button>
            <Dialog.Close asChild>
              <Button variant="outline">Cancel</Button>
            </Dialog.Close>
          </div>
        </DialogContent>
      </Dialog.Root>
    </>
  )
}
