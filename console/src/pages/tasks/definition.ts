import { inspectJSON } from '@/api/json'
export const example = {
  type: 'echo',
  version: '1',
  schema: '1',
  input: '{"topic":"AgentScope"}',
  config: '{"delay_ms":200}',
  priority: '5',
  attempts: '3',
  timeout: '300',
  deadline: '',
}
export type Draft = typeof example
const bytes = (text: string) => new TextEncoder().encode(text).length
function integer(s: string, min: number, max: number) {
  const n = Number(s)
  if (!/^-?\d+$/.test(s) || !Number.isSafeInteger(n) || n < min || n > max)
    throw Error('Check priority, attempt limit and timeout. Use whole numbers in range.')
  return n
}
export function definition(d: Draft) {
  for (const [value, limit] of [
    [d.type, 128],
    [d.version, 64],
    [d.schema, 64],
  ] as const) {
    if (!value || value.trim() !== value || bytes(value) > limit)
      throw Error(
        'Enter an agent type (128 bytes), version and schema (64 bytes each) without surrounding spaces.',
      )
  }
  for (const text of [d.input, d.config]) {
    if (bytes(text) > 4194304) throw Error('Input and config must each fit within 4 MiB.')
    try {
      inspectJSON(text)
    } catch {
      throw Error('Use valid JSON with unique object keys.')
    }
  }
  if (d.input.trim() === 'null' || !d.config.trim().startsWith('{'))
    throw Error('Input cannot be null. Config must be an object.')
  const date = d.deadline ? new Date(d.deadline) : undefined
  if (date && !(date.getTime() > Date.now())) throw Error('Choose a future deadline.')
  const policy = {
    priority: integer(d.priority, -2147483648, 2147483647),
    max_attempts: integer(d.attempts, 1, 2147483647),
    timeout_seconds: integer(d.timeout, 1, 9223372036),
    deadline_at: date?.toISOString(),
  }
  const fields = JSON.stringify({
    agent_type: d.type,
    agent_version: d.version,
    schema_version: d.schema,
    execution_policy: policy,
  })
  const body = fields.slice(0, -1) + ',"input":' + d.input + ',"config":' + d.config + '}'
  if (bytes(body) > 8388608) throw Error('The whole request must fit within 8 MiB.')
  return body
}
export function freeze(d: Draft) {
  return { body: definition(d), key: crypto.randomUUID(), at: Date.now(), draft: d }
}
export function replayable(request: ReturnType<typeof freeze>) {
  return Date.now() - request.at < 86400000
}
