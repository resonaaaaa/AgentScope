import { createContext, useContext, useSyncExternalStore } from 'react'
import type { ConnectionController } from './controller'

export const ConnectionContext = createContext<ConnectionController | null>(null)

export function useConnection() {
  const c = useContext(ConnectionContext)
  if (!c) throw Error('Missing connection provider')
  const view = useSyncExternalStore(c.subscribe, c.snapshot)
  return {
    ...view,
    api: c.operations(view.session),
    adminApi: c.adminOperations(view.admin.session),
    disconnect: c.disconnect,
    disconnectAdmin: c.disconnectAdmin,
    test: c.test,
    testAdmin: c.testAdmin,
    save: c.save,
  }
}

export function useAdminConnection() {
  const c = useConnection()
  return {
    origin: c.origin,
    mode: c.mode,
    address: c.address,
    ownerConnected: Boolean(c.api),
    ...c.admin,
    api: c.adminApi,
    test: c.testAdmin,
    disconnect: c.disconnectAdmin,
  }
}
