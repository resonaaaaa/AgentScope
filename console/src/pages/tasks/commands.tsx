import { useLocale } from '@/i18n'
import { useState, useEffect, useRef } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useNavigate } from 'react-router-dom'
import { Plus } from 'lucide-react'
import { Button, Dialog, DialogContent, Input, Alert, toast } from '@/components/ui'
import { APIError } from '@/api/errors'
import type { Task } from '@/api/tasks'
import { resourceKey } from '@/app/query-client'
import type { Session } from './index'
import { example, freeze, replayable, type Draft } from './definition'
import { Problem } from './shared'
import { newest } from './filters'

function useCommand() {
  const [busy, setBusy] = useState(false)
  const active = useRef<AbortController | null>(null)
  useEffect(() => () => active.current?.abort(), [])
  return {
    busy,
    submit: async (fn: (s: AbortSignal) => Promise<void>) => {
      if (active.current) return
      const c = new AbortController()
      active.current = c
      setBusy(true)
      try {
        await fn(c.signal)
      } finally {
        active.current = null
        if (!c.signal.aborted) setBusy(false)
      }
    },
  }
}
export function Create({ api, session, back }: Session & { back: object }) {
  const { tr, label } = useLocale()
  const cache = useQueryClient(),
    navigate = useNavigate()
  const [open, setOpen] = useState(false)
  const warning = tr(
    'The task may already exist. Closing loses this request key. Check the list before creating another task.',
  )
  const [draft, setDraft] = useState(example)
  const [pending, setPending] = useState<ReturnType<typeof freeze>>()
  const [error, setError] = useState<unknown>()
  const [notice, setNotice] = useState('')
  const { busy, submit } = useCommand()
  const edited = pending && pending.draft !== draft
  useEffect(() => {
    if (!pending && !busy) return
    function warn(e: BeforeUnloadEvent) {
      e.preventDefault()
      e.returnValue = true
    }
    window.addEventListener('beforeunload', warn)
    return () => window.removeEventListener('beforeunload', warn)
  }, [pending, busy])
  function change(next: boolean) {
    if (!next && (busy || (pending && !window.confirm(warning)))) return
    setOpen(next)
    setPending(undefined)
    setDraft(example)
    setNotice('')
    setError(null)
  }
  function send() {
    if (
      edited &&
      !window.confirm(
        tr(
          'This edit creates a new task. Check the list for the previous request first. Continue?',
        ),
      )
    )
      return
    let request
    try {
      request = pending && !edited ? pending : freeze(draft)
    } catch (e) {
      setNotice(e instanceof Error ? e.message : tr('Invalid definition'))
      return
    }
    if (!replayable(request)) {
      setNotice(
        tr('The 24-hour retry window expired. Check the task list before creating another task.'),
      )
      return
    }
    const frozen = request
    setError(null)
    setNotice('')
    void submit(async (signal) => {
      try {
        const res = await api.createTask(frozen.body, frozen.key, signal)
        if (signal.aborted || api.signal.aborted) return
        void cache.invalidateQueries({ queryKey: ['tasks', session] })
        setPending(undefined)
        setOpen(false)
        toast(
          res.status === 201
            ? tr('Task created')
            : tr('Existing task found · showing current status'),
        )
        void navigate('/tasks/' + encodeURIComponent(res.data.task_id), { state: back })
      } catch (e) {
        if (signal.aborted || api.signal.aborted) return
        setError(e)
        setPending(e instanceof APIError && e.status >= 400 && e.status < 500 ? undefined : frozen)
      }
    })
  }
  function field(key: keyof Draft, label: string, type = 'text') {
    const props = {
      value: draft[key],
      onChange: (e: { target: { value: string } }) => {
        setDraft({ ...draft, [key]: e.target.value })
        setNotice('')
        setError(null)
      },
    }
    return (
      <label>
        {label}
        {type === 'json' ? (
          <textarea className="field font-mono" rows={3} spellCheck={false} {...props} />
        ) : (
          <Input type={type} {...props} />
        )}
      </label>
    )
  }
  return (
    <Dialog.Root open={open} onOpenChange={change}>
      <Dialog.Trigger asChild>
        <Button>
          <Plus />
          {tr('Create task')}
        </Button>
      </Dialog.Trigger>
      <DialogContent className="editor">
        <Dialog.Title>{tr('Create task')}</Dialog.Title>
        <Dialog.Description>
          {tr('Edit the echo example. The scheduler selects a matching worker.')}
        </Dialog.Description>
        <form
          autoComplete="off"
          onSubmit={(e) => {
            e.preventDefault()
            send()
          }}
        >
          <fieldset disabled={busy}>
            <div className="editor-row">
              {field('type', tr('Agent type'))}
              {field('version', tr('Agent version'))}
              {field('schema', tr('Schema'))}
            </div>
            {field('input', tr('Input JSON'), 'json')}
            {field('config', tr('Config JSON'), 'json')}
            <h3>{tr('Execution policy')}</h3>
            <div className="editor-row">
              {field('priority', tr('Priority'), 'number')}
              {field('attempts', tr('Max attempts'), 'number')}
              {field('timeout', tr('Timeout (s)'), 'number')}
            </div>
            {field(
              'deadline',
              tr('Deadline · optional · ') + Intl.DateTimeFormat().resolvedOptions().timeZone,
              'datetime-local',
            )}
          </fieldset>
          {notice && <Alert>{label(notice)}</Alert>}
          <Problem error={error} />
          {pending && (
            <Alert>
              {edited
                ? tr('Edits will submit a new task with a new key.')
                : tr('Retry sends the original request with the same key. ')}
              {warning}
            </Alert>
          )}
          <div className="cluster justify-end">
            <Dialog.Close asChild>
              <Button variant="outline" disabled={busy}>
                {tr('Close form')}
              </Button>
            </Dialog.Close>
            <Button busy={busy} type="submit">
              {pending && !edited
                ? tr('Retry original request')
                : edited
                  ? tr('Create new task')
                  : tr('Confirm creation')}
            </Button>
          </div>
        </form>
      </DialogContent>
    </Dialog.Root>
  )
}
export function Cancel({
  api,
  session,
  task,
  reload,
}: Session & { task: Task; reload: () => void }) {
  const { tr, label } = useLocale()
  const cache = useQueryClient()
  const { busy, submit } = useCommand()
  const [open, set] = useState(false)
  const [error, setError] = useState<unknown>()
  if (!['pending', 'running'].includes(task.status)) return null
  function cancel() {
    setError(null)
    void submit(async (signal) => {
      try {
        const updated = await api.cancelTask(task.task_id, signal)
        if (signal.aborted || api.signal.aborted) return
        cache.setQueryData<Task>(resourceKey('task', session, { taskID: task.task_id }), (old) =>
          old ? newest(old, { ...old, ...updated }) : undefined,
        )
        toast(tr('Runtime returned ') + label(updated.status))
        set(false)
      } catch (e) {
        if (!signal.aborted && !api.signal.aborted) setError(e)
      } finally {
        if (!signal.aborted && !api.signal.aborted) {
          reload()
          void cache.invalidateQueries({ queryKey: ['tasks', session] })
        }
      }
    })
  }
  return (
    <Dialog.Root
      open={open}
      onOpenChange={(next) => {
        if (!busy) {
          set(next)
          setError(null)
        }
      }}
    >
      <Dialog.Trigger asChild>
        <Button variant="outline">{tr('Cancel task')}</Button>
      </Dialog.Trigger>
      <DialogContent>
        <Dialog.Title>{tr('Cancel this task?')}</Dialog.Title>
        <Dialog.Description>
          {tr(
            'Task {id} may already have performed external actions. A running task may finish before cancellation.',
            { id: task.task_id },
          )}
        </Dialog.Description>
        <Problem error={error} />
        <div className="cluster justify-end mt-5">
          <Dialog.Close asChild>
            <Button variant="outline" disabled={busy}>
              {tr('Keep task')}
            </Button>
          </Dialog.Close>
          <Button busy={busy} onClick={cancel}>
            {tr('Confirm cancellation')}
          </Button>
        </div>
      </DialogContent>
    </Dialog.Root>
  )
}
