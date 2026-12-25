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
    disconnect: c.disconnect,
    test: c.test,
    save: c.save,
  }
}
