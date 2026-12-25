import { statuses, type TaskRow } from '@/api/tasks'
export function filters(q: URLSearchParams) {
  const status = q.get('status') ?? '',
    limit = Number(q.get('limit'))
  return {
    status: statuses.includes(status) ? status : '',
    limit: [10, 20, 50, 100].includes(limit) ? limit : 20,
    cursor: q.get('cursor') || '',
  }
}
export function matches(rows: TaskRow[], q: URLSearchParams) {
  const from = q.get('from'),
    to = q.get('to'),
    agent = q.get('agent'),
    order = q.get('sort')
  const items = rows.filter(
    (t) =>
      (!agent || t.agent_type === agent) &&
      (!from || Date.parse(t.created_at) >= Date.parse(from)) &&
      (!to || Date.parse(t.created_at) < Date.parse(to)),
  )
  if (order === 'oldest' || order === 'attempts')
    items.sort(
      (a, b) =>
        (order === 'oldest'
          ? Date.parse(a.created_at) - Date.parse(b.created_at)
          : b.attempt_count - a.attempt_count) || a.task_id.localeCompare(b.task_id),
    )
  return items
}
export function newest<T extends { version: number }>(old: T | undefined, next: T) {
  return old && old.version > next.version ? old : next
}
