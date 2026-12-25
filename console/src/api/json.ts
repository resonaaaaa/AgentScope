// JSON.parse validates grammar. Walk tokens separately so duplicate keys and
// numeric literals that cannot round-trip through a JS number remain visible.
export function inspectJSON(text: string, mask = false) {
  const value: unknown = JSON.parse(text)
  const tokens = /"(?:\\.|[^"\\])*"|[{}[\],:]|[^\s{}[\],:"]+/gy
  const fields = new Map<string, string>()
  const output: string[] = []
  let start = 0
  function take() {
    while (/\s/.test(text[tokens.lastIndex] ?? '')) tokens.lastIndex++
    start = tokens.lastIndex
    const token = tokens.exec(text)?.[0]
    if (!token) throw Error('Invalid JSON')
    return token
  }
  function visit(token: string, depth: number, hidden = false) {
    if (depth > 512) throw Error('JSON too deeply nested')
    function emit(t: string) {
      if (!hidden) output.push(t)
    }
    emit(token)
    if (token !== '{' && token !== '[') return
    const close = token === '{' ? '}' : ']'
    const keys = new Set<string>()
    let t = take()
    while (t !== close) {
      let key: string | undefined
      if (token === '{') {
        key = JSON.parse(t) as string
        if (keys.has(key)) throw Error('Duplicate JSON key')
        keys.add(key)
        emit(t)
        emit(take())
        t = take()
      }
      const pos = start
      const redact =
        mask &&
        key !== undefined &&
        /pass(word|wd)?|token|credential|secret|auth|api[_-]?key|private[_-]?key|cookie/i.test(key)
      if (redact) emit('"••••"')
      visit(t, depth + 1, hidden || redact)
      if (depth === 0 && key !== undefined) fields.set(key, text.slice(pos, tokens.lastIndex))
      t = take()
      if (t === ',') {
        emit(t)
        t = take()
      }
    }
    emit(close)
  }
  visit(take(), 0)
  return { value, fields, display: output.join('') }
}
