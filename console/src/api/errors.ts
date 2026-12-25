export class APIError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
    readonly requestID?: string,
  ) {
    super(message)
    this.name = 'APIError'
  }
}
const responses: Record<number, [string, string]> = {
  400: ['invalid_task_input', 'Check request parameters and the Runtime version.'],
  401: ['unauthorized', 'This token was not accepted. Enter a valid Owner token.'],
  403: ['forbidden', 'This identity does not have Owner access. Check its permissions.'],
  404: ['not_found', 'Check the Runtime address and the /v1 proxy route.'],
  409: ['task_state_conflict', 'The Runtime reported a conflict. Check its state and retry.'],
}
export function httpError(status: number, body: unknown, id?: string) {
  const [fallback, message] =
    responses[status] ??
    (status >= 500
      ? ['server_error', 'Check the Runtime service and gateway, then try again.']
      : ['unexpected_status', 'Check the Runtime address and HTTP response.'])
  const code = body && typeof body === 'object' && 'error' in body ? body.error : null
  const allowed: Record<string, number> = {
    invalid_task_input: 400,
    invalid_request: 400,
    unauthorized: 401,
    forbidden: 403,
    preview_disabled: 403,
    not_found: 404,
    task_not_found: 404,
    worker_not_found: 404,
    task_state_conflict: 409,
    idempotency_conflict: 409,
    worker_registration_changed: 409,
    worker_offline: 409,
    worker_heartbeat_expired: 409,
    recording_corrupt: 409,
    recording_budget_exceeded: 409,
    window_invalid: 409,
    preview_rejected: 422,
    internal_error: 500,
    storage_unavailable: 503,
    recording_disabled: 503,
    recording_unavailable: 503,
    metrics_unavailable: 503,
    metrics_not_configured: 503,
  }
  const customMessages: Record<string, string> = {
    idempotency_conflict: 'This key already belongs to a different request. Review the original task.',
    worker_not_found: 'Worker not found.',
    worker_registration_changed:
      'Worker re-registered with a new registration ID. Refresh and review the latest state.',
    worker_offline: 'Worker is already offline and cannot be drained.',
    worker_heartbeat_expired:
      'Worker heartbeat has expired. Verify liveness before draining.',
    recording_disabled: 'Recording read store is not configured on this Runtime.',
    recording_unavailable: 'Recording store is temporarily unavailable. Try refreshing later.',
    recording_corrupt: 'Recording failed integrity or binding metadata verification.',
    recording_budget_exceeded:
      'Recording exceeds the projection budget. Browse raw event pages instead.',
    window_invalid: 'The pinned recording window is no longer valid. Refresh to load the latest window.',
    preview_disabled: 'Payload preview is disabled by server policy.',
    preview_rejected: 'Payload cannot be safely previewed or exceeds the preview input budget.',
    metrics_unavailable: 'Metrics backend (Prometheus) is temporarily unreachable.',
    metrics_not_configured: 'Metrics backend (Prometheus) is not configured on this Runtime.',
  }
  const resolvedCode = typeof code === 'string' && allowed[code] === status ? code : fallback
  return new APIError(status, resolvedCode, customMessages[resolvedCode] ?? message, id)
}
export function networkError() {
  return new APIError(
    0,
    'network',
    'Cannot reach the Runtime. Check your network, gateway or cross-origin policy.',
  )
}
export function cancelled() {
  return new APIError(0, 'cancelled', 'Request cancelled.')
}
