import { APIError } from './errors'
import { event, type TaskEvent, type OwnerAPI } from './tasks'
const malformed = () =>
  new APIError(
    200,
    'protocol',
    'Event history is inconsistent. Retry from the last confirmed event.',
  )
const finished = new Set(['TaskSucceeded', 'TaskFailed', 'TaskCancelled'])

export class Frames {
  private decoder = new TextDecoder('utf-8', { fatal: true })
  private buffer = '';
  *push(bytes: Uint8Array) {
    try {
      this.buffer += this.decoder.decode(bytes, { stream: true })
    } catch {
      throw malformed()
    }
    let boundary
    while ((boundary = /\r?\n\r?\n/.exec(this.buffer))) {
      const frame = this.buffer.slice(0, boundary.index)
      this.buffer = this.buffer.slice(boundary.index + boundary[0].length)
      let id = '',
        kind = ''
      const data: string[] = []
      for (const line of frame.split(/\r?\n/)) {
        if (line.startsWith(':')) continue
        const pos = line.indexOf(':')
        if (pos < 0) continue
        const value = line.slice(pos + 1).replace(/^ /, '')
        switch (line.slice(0, pos)) {
          case 'id':
            id = value
            break
          case 'event':
            kind = value
            break
          case 'data':
            data.push(value)
            break
        }
      }
      if (!data.length) continue
      let item: TaskEvent
      try {
        item = event.parse(JSON.parse(data.join('\n')))
      } catch {
        throw malformed()
      }
      if (id !== String(item.sequence) || kind !== item.event_type) throw malformed()
      yield item
    }
    if (this.buffer.length > 8388608) throw malformed()
  }
}
export class Timeline {
  cursor = 0
  items: TaskEvent[] = []
  settled = false
  constructor(readonly id: string) {}
  apply(e: TaskEvent, notify: (next: TaskEvent[]) => void) {
    if (e.task_id !== this.id || !Number.isSafeInteger(e.sequence) || e.sequence < 1)
      throw malformed()
    if (this.items.some((v) => (v.sequence === e.sequence) !== (e.event_id === v.event_id)))
      throw malformed()
    if (e.sequence <= this.cursor) return
    if (e.sequence !== this.cursor + 1)
      throw new APIError(200, 'gap', 'Missing events. Reading history again.')
    const next = [...this.items.slice(-499), e]
    notify(next)
    this.items = next
    this.settled = finished.has(e.event_type)
    this.cursor = e.sequence
  }
}
export function retryDelay(n: number) {
  return Math.min(16000, 1000 * 2 ** (n - 1)) + Math.floor(Math.random() * 250)
}

interface Sink {
  items: (values: TaskEvent[]) => void
  status: (value: string, error?: unknown) => void
  refresh: () => Promise<boolean>
}
// A single connection loop owns the reader, backoff and history cursor.
// Each restart cancels the entire previous cycle, including delayed refreshes.
export function subscribe(api: OwnerAPI, id: string, sink: Sink) {
  const line = new Timeline(id)
  let cycle: AbortController | undefined,
    opened = false
  let stopped = false
  const pause = () => cycle?.abort()
  function restart() {
    pause()
    if (stopped || api.signal.aborted || document.hidden) return
    cycle = new AbortController()
    const signal = AbortSignal.any([api.signal, cycle.signal])
    let timer: ReturnType<typeof setTimeout> | undefined
    let failures = 0,
      corrupt = 0,
      polling = false
    const status = (value: string, error?: unknown) => {
      if (!signal.aborted) sink.status(value, error)
    }
    function schedule() {
      if (timer) return
      timer = setTimeout(() => {
        timer = undefined
        if (!signal.aborted) void sink.refresh().catch(() => status('Refresh failed'))
      }, 250)
    }
    function apply(e: TaskEvent) {
      signal.throwIfAborted()
      line.apply(e, (items) => {
        sink.items(items)
        schedule()
      })
    }
    function wait(ms: number) {
      return new Promise<void>((resolve) => {
        const end = () => {
          clearTimeout(handle)
          signal.removeEventListener('abort', end)
          resolve()
        }
        const handle = setTimeout(end, ms)
        signal.addEventListener('abort', end, { once: true })
      })
    }
    signal.addEventListener('abort', () => clearTimeout(timer), { once: true })
    async function history() {
      while (!signal.aborted && !line.settled) {
        const batch = await api.events(id, line.cursor, signal)
        const before = line.cursor
        for (const e of batch) {
          apply(e)
          if (line.settled) break
        }
        if (batch.length < 100) break
        if (before === line.cursor) throw malformed()
        await wait(0)
      }
    }
    async function verify() {
      clearTimeout(timer)
      timer = undefined
      signal.throwIfAborted()
      const done = await sink.refresh()
      signal.throwIfAborted()
      if (done && !line.settled) {
        await history()
        clearTimeout(timer)
        timer = undefined
        if (!line.settled) throw malformed()
      }
      if (done) {
        status('Settled')
        return true
      }
      if (line.settled) throw malformed()
      return false
    }
    async function run() {
      while (!signal.aborted) {
        try {
          if (!polling) status('Reading history')
          await history()
          signal.throwIfAborted()
          if (line.settled || polling || failures) {
            if (await verify()) return
          }
          if (polling) {
            status('Live updates paused · polling every 15s')
            await wait(15000)
            continue
          }
          const reconnect = opened
          opened = true
          await api.stream(id, line.cursor, reconnect, signal, async (reader, beat) => {
            status('Live')
            const parser = new Frames()
            const since = Date.now()
            while (!signal.aborted) {
              const { done, value } = await reader.read()
              if (done) break
              beat()
              if (Date.now() - since >= 15000) failures = 0
              for (const e of parser.push(value)) {
                apply(e)
                corrupt = 0
                if (line.settled) return
              }
            }
          })
          if (await verify()) return
          await history()
          if (line.settled && (await verify())) return
          throw new APIError(0, 'eof', 'Stream closed before settlement.')
        } catch (e) {
          if (signal.aborted) return
          const error = e instanceof APIError ? e : malformed()
          if ([401, 403, 404].includes(error.status)) {
            status('Subscription stopped', error)
            return
          }
          if (line.settled) {
            status('Terminal event received · verification failed', error)
            return
          }
          if (['gap', 'protocol', 'invalid_response'].includes(error.code)) {
            if (++corrupt > 1) {
              status('History paused', error)
              return
            }
            status('Repairing history', error)
            continue
          }
          if (polling) {
            status('Live updates paused · polling every 15s', error)
            await wait(15000)
            continue
          }
          failures++
          polling = failures >= 5
          status(polling ? 'Live updates paused · polling every 15s' : 'Reconnecting', error)
          await wait(retryDelay(failures))
        }
      }
    }
    void run()
  }
  const visible = () => {
    if (document.hidden) {
      pause()
      sink.status('Paused')
    } else restart()
  }
  document.addEventListener('visibilitychange', visible)
  restart()
  return {
    restart,
    close() {
      stopped = true
      pause()
      document.removeEventListener('visibilitychange', visible)
    },
  }
}
