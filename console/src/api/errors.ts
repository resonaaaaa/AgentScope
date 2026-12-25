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
    unauthorized: 401,
    forbidden: 403,
    task_not_found: 404,
    task_state_conflict: 409,
    idempotency_conflict: 409,
    internal_error: 500,
    storage_unavailable: 503,
  }
  return new APIError(
    status,
    typeof code === 'string' && allowed[code] === status ? code : fallback,
    code === 'idempotency_conflict' && status === 409
      ? 'This key already belongs to a different request. Review the original task.'
      : message,
    id,
  )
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
