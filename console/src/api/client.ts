import type { ZodType } from 'zod'
import { APIError, cancelled, httpError, networkError } from './errors'
export interface Transport {
  origin: string
  token: string
  signal: AbortSignal
  timeoutMs?: number
}
function requestID(response: Response, body: unknown, token: string) {
  const field =
    body && typeof body === 'object' && 'request_id' in body ? body.request_id : undefined
  for (const id of [response.headers.get('X-Request-ID'), field]) {
    if (typeof id === 'string' && /^[a-zA-Z0-9_.-]{1,128}$/.test(id) && !id.includes(token))
      return id
  }
}

// Endpoint paths are supplied by API modules, never by the address editor.
export async function getJSON<T>(transport: Transport, path: `/${string}`, schema: ZodType<T>) {
  const { origin, signal, token, timeoutMs = 10000 } = transport
  const timeout = new AbortController()
  const timer = setTimeout(() => timeout.abort(), timeoutMs)
  const combined = AbortSignal.any([signal, timeout.signal])
  try {
    combined.throwIfAborted()
    const response = await fetch(origin + '/v1' + path, {
      method: 'GET',
      headers: { Accept: 'application/json', Authorization: 'Bearer ' + token },
      signal: combined,
      cache: 'no-store',
      redirect: 'error',
      credentials: 'omit',
      referrerPolicy: 'no-referrer',
    })
    const json = /^application\/(?:[\w.+-]+\+)?json(?:\s*;|$)/i.test(
      response.headers.get('Content-Type') ?? '',
    )
    const body: unknown = json ? await response.json().catch(() => null) : null
    combined.throwIfAborted()
    const id = requestID(response, body, token)
    if (response.status !== 200) throw httpError(response.status, body, id)
    const decoded = schema.safeParse(body)
    if (!decoded.success)
      throw new APIError(
        200,
        'invalid_response',
        'Expected a valid Runtime response. Check the API gateway and server version.',
        id,
      )
    return { data: decoded.data, requestID: id }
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
