import { describe, expect, it } from 'vitest'
import { buildTraceViewerURL, isValidTraceID } from './trace-viewer'

const validID = '4bf92f3577b34da6a3ce929d0e0e4736'

describe('trace-viewer helper', () => {
  it('validates 32-hex non-zero trace IDs', () => {
    expect(isValidTraceID(validID)).toBe(true)
    expect(isValidTraceID('00000000000000000000000000000000')).toBe(false)
    expect(isValidTraceID('4BF92F3577B34DA6A3CE929D0E0E4736')).toBe(false)
    expect(isValidTraceID('short')).toBe(false)
    expect(isValidTraceID('')).toBe(false)
  })

  it('builds safe external URLs only for https or explicit loopback templates', () => {
    expect(buildTraceViewerURL(validID, 'https://tempo.example.com/trace/{trace_id}')).toBe(
      `https://tempo.example.com/trace/${validID}`,
    )
    expect(buildTraceViewerURL(validID, 'http://127.0.0.1:16686/trace/{trace_id}')).toBe(
      `http://127.0.0.1:16686/trace/${validID}`,
    )
    expect(buildTraceViewerURL(validID, 'http://tempo.example.com/trace/{trace_id}')).toBeNull()
    expect(buildTraceViewerURL(validID, 'javascript:alert({trace_id})')).toBeNull()
    expect(buildTraceViewerURL(validID, 'https://user:pass@tempo.example.com/{trace_id}')).toBeNull()
    expect(buildTraceViewerURL(validID, 'https://tempo.example.com/no-placeholder')).toBeNull()
    expect(buildTraceViewerURL('invalid', 'https://tempo.example.com/trace/{trace_id}')).toBeNull()
  })
})
