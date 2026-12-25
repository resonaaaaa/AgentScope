import { LanguageProvider } from '@/i18n'
import { useState, useEffect, type ReactNode } from 'react'
import { QueryClientProvider } from '@tanstack/react-query'
import { ConnectionContext } from './connection'
import { ConnectionController } from './connection/controller'
import { createQueryClient } from './query-client'
export function Providers({ children }: { children: ReactNode }) {
  const [cache] = useState(createQueryClient)
  const [controller] = useState(() => new ConnectionController(cache))
  useEffect(() => {
    window.addEventListener('pagehide', controller.disconnect)
    return () => {
      window.removeEventListener('pagehide', controller.disconnect)
      controller.disconnect()
    }
  }, [controller])
  return (
    <LanguageProvider>
      <QueryClientProvider client={cache}>
        <ConnectionContext.Provider value={controller}>{children}</ConnectionContext.Provider>
      </QueryClientProvider>
    </LanguageProvider>
  )
}
