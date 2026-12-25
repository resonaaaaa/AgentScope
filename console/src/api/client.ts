import type { ZodType } from 'zod'
import { APIError, cancelled, httpError, networkError } from './errors'
import { inspectJSON } from './json'
export interface Transport {
  origin: string
  token: string
  signal: AbortSignal
  timeoutMs?: number
}
type Options = { post?: boolean; body?: string; key?: string; last?: number; stream?: boolean }
function requestID(response: Response, body: unknown, token: string) {
  const field =
    body && typeof body === 'object' && 'request_id' in body ? body.request_id : undefined
  for (const id of [response.headers.get('X-Request-ID'), field]) {
    if (typeof id === 'string' && /^[a-zA-Z0-9_.-]{1,128}$/.test(id) && !id.includes(token))
      return id
  }
}
export const invalid = (id?: string) =>
  new APIError(
    200,
    'invalid_response',
    'Expected a valid Runtime response. Check the API gateway and server version.',
    id,
  )
export async function send<T>(
  transport: Transport,
  path: `/${string}`,
  options: Options,
  consume: (response: Response, reset: () => void) => Promise<T>,
) {
  const { origin, token, signal, timeoutMs = 10000 } = transport
  const timeout = new AbortController()
  let timer = setTimeout(() => timeout.abort(), timeoutMs)
  const heartbeat = () => {
    clearTimeout(timer)
    timer = setTimeout(() => timeout.abort(), 45000)
  }
  const combined = AbortSignal.any([signal, timeout.signal])
  try {
    combined.throwIfAborted()
    const headers: Record<string, string> = {
      Accept: options.stream ? 'text/event-stream' : 'application/json',
      Authorization: 'Bearer ' + token,
    }
    if (options.body) headers['Content-Type'] = 'application/json'
    if (options.key) headers['Idempotency-Key'] = options.key
    if (options.last !== undefined) headers['Last-Event-ID'] = String(options.last)
    const init: RequestInit = {
      method: options.post ? 'POST' : 'GET',
      headers,
      signal: combined,
      cache: 'no-store',
      redirect: 'error',
      credentials: 'omit',
      referrerPolicy: 'no-referrer',
    }
    if (options.body) init.body = options.body
    const response = await fetch(origin + '/v1' + path, init)
    if (response.status !== 200 && !(response.status === 201 && options.key)) {
      const body: unknown = await response.json().catch(() => null)
      throw httpError(response.status, body, requestID(response, body, token))
    }
    if (combined.aborted) {
      await response.body?.cancel()
      combined.throwIfAborted()
    }
    const result = await consume(response, heartbeat)
    combined.throwIfAborted()
    return result
  } catch (error) {
    if (signal.aborted) throw cancelled()
    if (timeout.signal.aborted)
      throw new APIError(0, 'timeout', 'The connection timed out. Check the service and retry.')
    if (error instanceof APIError) throw error
    throw networkError()
  } finally {
    clearTimeout(timer)
  }
}
export function getJSON<T>(
  transport: Transport,
  path: `/${string}`,
  schema: ZodType<T>,
  options: Options = {},
  raw = false,
) {
  return send(transport, path, options, async (response) => {
    const id = requestID(response, null, transport.token)
    if (
      !/^application\/(?:[\w.+-]+\+)?json(?:\s*;|$)/i.test(
        response.headers.get('Content-Type') ?? '',
      )
    )
      throw invalid(id)
    const text = await response.text()
    let body: unknown
    try {
      if (raw) {
        const { fields, value } = inspectJSON(text)
        if (!value || typeof value !== 'object') throw invalid()
        body = {
          ...value,
          input: fields.get('input'),
          config: fields.get('config'),
          result: fields.get('result'),
        }
      } else body = JSON.parse(text)
    } catch {
      throw invalid(id)
    }
    const decoded = schema.safeParse(body)
    const rid = requestID(response, body, transport.token)
    if (!decoded.success) throw invalid(rid)
    return { status: response.status, data: decoded.data, requestID: rid }
  })
}
