const TRACE_ID_RE = /^[0-9a-f]{32}$/
const ZERO_TRACE_ID = '00000000000000000000000000000000'
const LOCAL_HOSTS = new Set(['127.0.0.1', 'localhost', '[::1]', '::1'])

export function isValidTraceID(value: string | undefined | null): value is string {
  if (!value) return false
  return TRACE_ID_RE.test(value) && value !== ZERO_TRACE_ID
}

export function getConfiguredTraceViewerTemplate(): string {
  const raw = import.meta.env.VITE_TRACE_VIEWER_URL_TEMPLATE
  return typeof raw === 'string' ? raw.trim() : ''
}

export function buildTraceViewerURL(
  traceID: string | undefined | null,
  template = getConfiguredTraceViewerTemplate(),
): string | null {
  if (!isValidTraceID(traceID) || !template) return null
  if (!template.includes('{trace_id}')) return null
  const candidate = template.replaceAll('{trace_id}', traceID)
  try {
    const parsed = new URL(candidate)
    if (parsed.username || parsed.password) return null
    if (parsed.protocol === 'https:') return parsed.toString()
    if (parsed.protocol === 'http:' && LOCAL_HOSTS.has(parsed.hostname)) {
      return parsed.toString()
    }
    return null
  } catch {
    return null
  }
}
