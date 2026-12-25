import { ownerAPI, type OwnerAPI } from '@/api/tasks'
import type { QueryClient } from '@tanstack/react-query'
import { probeOwner } from '@/api/runtime'
import { APIError, networkError } from '@/api/errors'
import { loadAddress, resolveTarget, saveAddress, type Target } from './address'

export type ConnectionStatus =
  'Disconnected' | 'Connecting' | 'Connected' | 'Unauthorized' | 'Unavailable'
interface State extends Target {
  status: ConnectionStatus
  session: number
  error?: APIError
  verifiedAt?: Date
  requestID?: string
  canRetry: boolean
}
export class ConnectionController {
  private listeners = new Set<() => void>()
  private secret = ''
  private lifetime = new AbortController()
  private api?: OwnerAPI
  operations = (session: number) =>
    session === this.state.session && this.state.status === 'Connected' ? this.api : undefined
  private request = 0
  private active?: AbortController
  private state: State
  constructor(
    private cache: QueryClient,
    address = loadAddress(),
    private probe = probeOwner,
  ) {
    const target = resolveTarget(address)
    if (!target) throw Error('Invalid Runtime origin')
    this.state = { ...target, status: 'Disconnected', session: 0, canRetry: false }
  }
  subscribe = (listener: () => void) => {
    this.listeners.add(listener)
    return () => {
      this.listeners.delete(listener)
    }
  }
  snapshot = () => this.state
  private publish(next: State) {
    this.state = next
    this.listeners.forEach((l) => l())
  }
  private reset(target: Target) {
    this.request++
    this.lifetime.abort()
    this.lifetime = new AbortController()
    this.api = undefined
    this.active?.abort()
    this.active = undefined
    this.secret = ''
    void this.cache.cancelQueries()
    this.cache.clear()
    const { origin, mode, address } = target
    this.publish({
      origin,
      mode,
      address,
      session: this.state.session + 1,
      status: 'Disconnected',
      canRetry: false,
    })
  }
  disconnect = () => this.reset(this.state)
  save = (address: string) => {
    const target = resolveTarget(address)
    if (!target) throw Error('Invalid Runtime origin')
    if (target.address !== this.state.address) this.reset(target)
    return saveAddress(target.address)
  }
  test = async (token?: string) => {
    if (this.active) return
    const next = token ?? this.secret
    if (!/^[\x21-\x7e]+$/.test(next)) return
    if (next !== this.secret) {
      this.disconnect()
      this.secret = next
    }
    const { address, mode, origin, session } = this.state
    const request = ++this.request
    const current = () => this.request === request && this.state.session === session
    this.active = new AbortController()
    const base = { origin, mode, address, session }
    this.publish({ ...base, status: 'Connecting', canRetry: false })
    try {
      const { requestID } = await this.probe({ origin, token: next, signal: this.active.signal })
      if (!current()) return
      this.api ??= ownerAPI({ origin, token: next, signal: this.lifetime.signal }, () => {
        if (this.state.session !== session) return
        this.disconnect()
        this.publish({
          ...this.state,
          status: 'Unauthorized',
          error: new APIError(401, 'unauthorized', 'Session expired. Enter a valid Owner token.'),
        })
      })
      this.publish({
        ...base,
        status: 'Connected',
        canRetry: true,
        requestID,
        verifiedAt: new Date(),
      })
    } catch (cause) {
      if (!current()) return
      const error = cause instanceof APIError ? cause : networkError()
      if (error.code === 'cancelled') {
        this.disconnect()
        return
      }
      const unauthorized = error.status === 401 || error.status === 403
      if (unauthorized) this.disconnect()
      this.publish({
        ...base,
        session: this.state.session,
        status: unauthorized ? 'Unauthorized' : 'Unavailable',
        error,
        requestID: error.requestID,
        canRetry: !unauthorized,
      })
    } finally {
      if (current()) this.active = undefined
    }
  }
}
