import { ownerAPI, type OwnerAPI } from '@/api/tasks'
import { adminAPI, probeOperator, type AdminAPI } from '@/api/workers'
import type { QueryClient } from '@tanstack/react-query'
import { probeOwner } from '@/api/runtime'
import { APIError, networkError } from '@/api/errors'
import { loadAddress, resolveTarget, saveAddress, type Target } from './address'

export type ConnectionStatus =
  'Disconnected' | 'Connecting' | 'Connected' | 'Unauthorized' | 'Unavailable'

export interface AdminState {
  status: ConnectionStatus
  session: number
  permissions: string[]
  error?: APIError
  verifiedAt?: Date
  requestID?: string
  canRetry: boolean
}

interface State extends Target {
  status: ConnectionStatus
  session: number
  error?: APIError
  verifiedAt?: Date
  requestID?: string
  canRetry: boolean
  admin: AdminState
}

const isAdminQuery = (queryKey: readonly unknown[]) =>
  typeof queryKey[0] === 'string' && queryKey[0].startsWith('admin:')

export class ConnectionController {
  private listeners = new Set<() => void>()
  private secret = ''
  private lifetime = new AbortController()
  private api?: OwnerAPI
  private request = 0
  private active?: AbortController

  private adminSecret = ''
  private adminLifetime = new AbortController()
  private adminApi?: AdminAPI
  private adminRequest = 0
  private adminActive?: AbortController

  private state: State

  operations = (session: number) =>
    session === this.state.session && this.state.status === 'Connected' ? this.api : undefined

  adminOperations = (session: number) =>
    session === this.state.admin.session && this.state.admin.status === 'Connected'
      ? this.adminApi
      : undefined

  constructor(
    private cache: QueryClient,
    address = loadAddress(),
    private probe = probeOwner,
    private operatorProbe = probeOperator,
  ) {
    const target = resolveTarget(address)
    if (!target) throw Error('Invalid Runtime origin')
    this.state = {
      ...target,
      status: 'Disconnected',
      session: 0,
      canRetry: false,
      admin: {
        status: 'Disconnected',
        session: 0,
        permissions: [],
        canRetry: false,
      },
    }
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

  private clearAdminCache() {
    void this.cache.cancelQueries({ predicate: (q) => isAdminQuery(q.queryKey) })
    this.cache.removeQueries({ predicate: (q) => isAdminQuery(q.queryKey) })
  }

  private resetOwnerOnly() {
    this.request++
    this.lifetime.abort()
    this.lifetime = new AbortController()
    this.api = undefined
    this.active?.abort()
    this.active = undefined
    this.secret = ''
    void this.cache.cancelQueries({ predicate: (q) => !isAdminQuery(q.queryKey) })
    this.cache.removeQueries({ predicate: (q) => !isAdminQuery(q.queryKey) })
  }

  private resetAdminOnly() {
    this.adminRequest++
    this.adminLifetime.abort()
    this.adminLifetime = new AbortController()
    this.adminApi = undefined
    this.adminActive?.abort()
    this.adminActive = undefined
    this.adminSecret = ''
    this.clearAdminCache()
  }

  private resetAll(target: Target) {
    this.request++
    this.lifetime.abort()
    this.lifetime = new AbortController()
    this.api = undefined
    this.active?.abort()
    this.active = undefined
    this.secret = ''

    this.adminRequest++
    this.adminLifetime.abort()
    this.adminLifetime = new AbortController()
    this.adminApi = undefined
    this.adminActive?.abort()
    this.adminActive = undefined
    this.adminSecret = ''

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
      admin: {
        session: this.state.admin.session + 1,
        status: 'Disconnected',
        permissions: [],
        canRetry: false,
      },
    })
  }

  disconnect = () => this.resetAll(this.state)

  disconnectAdmin = () => {
    this.resetAdminOnly()
    this.publish({
      ...this.state,
      admin: {
        session: this.state.admin.session + 1,
        status: 'Disconnected',
        permissions: [],
        canRetry: false,
      },
    })
  }

  save = (address: string) => {
    const target = resolveTarget(address)
    if (!target) throw Error('Invalid Runtime origin')
    if (target.address !== this.state.address) this.resetAll(target)
    return saveAddress(target.address)
  }

  test = async (token?: string) => {
    if (this.active) return
    const next = token ?? this.secret
    if (!/^[\x21-\x7e]+$/.test(next)) return
    if (next !== this.secret) {
      this.resetOwnerOnly()
      this.secret = next
      this.publish({
        ...this.state,
        session: this.state.session + 1,
        status: 'Disconnected',
        error: undefined,
        verifiedAt: undefined,
        requestID: undefined,
        canRetry: false,
      })
    }
    const { address, mode, origin, session } = this.state
    const request = ++this.request
    const current = () => this.request === request && this.state.session === session
    this.active = new AbortController()
    this.publish({
      ...this.state,
      origin,
      mode,
      address,
      session,
      status: 'Connecting',
      error: undefined,
      canRetry: false,
    })
    try {
      const { requestID } = await this.probe({ origin, token: next, signal: this.active.signal })
      if (!current()) return
      this.api ??= ownerAPI({ origin, token: next, signal: this.lifetime.signal }, () => {
        if (this.state.session !== session) return
        this.resetOwnerOnly()
        this.publish({
          ...this.state,
          session: this.state.session + 1,
          status: 'Unauthorized',
          verifiedAt: undefined,
          requestID: undefined,
          canRetry: false,
          error: new APIError(401, 'unauthorized', 'Session expired. Enter a valid Owner token.'),
        })
      })
      this.publish({
        ...this.state,
        origin,
        mode,
        address,
        session,
        status: 'Connected',
        canRetry: true,
        error: undefined,
        requestID,
        verifiedAt: new Date(),
      })
    } catch (cause) {
      if (!current()) return
      const error = cause instanceof APIError ? cause : networkError()
      if (error.code === 'cancelled') {
        this.resetOwnerOnly()
        this.publish({
          ...this.state,
          session: this.state.session + 1,
          status: 'Disconnected',
          error: undefined,
          verifiedAt: undefined,
          requestID: undefined,
          canRetry: false,
        })
        return
      }
      const unauthorized = error.status === 401 || error.status === 403
      if (unauthorized) {
        this.resetOwnerOnly()
      }
      this.publish({
        ...this.state,
        session: unauthorized ? this.state.session + 1 : this.state.session,
        status: unauthorized ? 'Unauthorized' : 'Unavailable',
        error,
        requestID: error.requestID,
        canRetry: !unauthorized,
      })
    } finally {
      if (current()) this.active = undefined
    }
  }

  testAdmin = async (token?: string) => {
    if (this.adminActive) return
    const next = token ?? this.adminSecret
    if (!/^[\x21-\x7e]+$/.test(next)) return
    if (next !== this.adminSecret) {
      this.resetAdminOnly()
      this.adminSecret = next
      this.publish({
        ...this.state,
        admin: {
          session: this.state.admin.session + 1,
          status: 'Disconnected',
          permissions: [],
          canRetry: false,
        },
      })
    }
    const origin = this.state.origin
    const adminSession = this.state.admin.session
    const request = ++this.adminRequest
    const current = () =>
      this.adminRequest === request && this.state.admin.session === adminSession
    this.adminActive = new AbortController()
    this.publish({
      ...this.state,
      admin: {
        ...this.state.admin,
        status: 'Connecting',
        error: undefined,
        canRetry: false,
      },
    })
    try {
      const { requestID, summary } = await this.operatorProbe({
        origin,
        token: next,
        signal: this.adminActive.signal,
      })
      if (!current()) return
      this.adminApi ??= adminAPI(
        { origin, token: next, signal: this.adminLifetime.signal },
        () => {
          if (this.state.admin.session !== adminSession) return
          this.resetAdminOnly()
          this.publish({
            ...this.state,
            admin: {
              session: this.state.admin.session + 1,
              status: 'Unauthorized',
              permissions: [],
              canRetry: false,
              error: new APIError(
                401,
                'unauthorized',
                'Admin session expired. Enter a valid Operator token.',
              ),
            },
          })
        },
      )
      this.publish({
        ...this.state,
        admin: {
          session: adminSession,
          status: 'Connected',
          permissions: summary.permissions,
          canRetry: true,
          requestID,
          verifiedAt: new Date(),
        },
      })
    } catch (cause) {
      if (!current()) return
      const error = cause instanceof APIError ? cause : networkError()
      if (error.code === 'cancelled') {
        this.disconnectAdmin()
        return
      }
      const unauthorized = error.status === 401 || error.status === 403
      if (unauthorized) {
        this.resetAdminOnly()
      }
      this.publish({
        ...this.state,
        admin: {
          session: unauthorized ? this.state.admin.session + 1 : this.state.admin.session,
          status: unauthorized ? 'Unauthorized' : 'Unavailable',
          permissions: [],
          error,
          requestID: error.requestID,
          canRetry: !unauthorized,
        },
      })
    } finally {
      if (current()) this.adminActive = undefined
    }
  }
}
