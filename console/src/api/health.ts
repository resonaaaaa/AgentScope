import { APIError, networkError, cancelled } from './errors'
export async function health(origin: string, kind: 'live' | 'ready', signal: AbortSignal) {
  const deadline = AbortSignal.timeout(5000)
  try {
    const res = await fetch(origin + '/health/' + kind, {
      signal: AbortSignal.any([signal, deadline]),
      credentials: 'omit',
      cache: 'no-store',
      redirect: 'error',
      referrerPolicy: 'no-referrer',
    })
    if (res.status === 503) throw new APIError(503, 'not_ready', 'Service unavailable (503)')
    if (
      res.status !== 200 ||
      (await res.text()).trim() ||
      res.headers.get('content-type')?.includes('html')
    )
      throw new APIError(res.status, 'probe_failed', 'Cannot verify probe. Check gateway routing.')
    return Date.now()
  } catch (e) {
    if (signal.aborted) throw cancelled()
    if (deadline.aborted) throw new APIError(0, 'timeout', 'Probe timed out')
    if (e instanceof APIError) throw e
    throw networkError()
  }
}
