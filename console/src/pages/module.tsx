import { Link } from 'react-router-dom'
import { ArrowLeft } from 'lucide-react'
import { useConnection } from '@/app/connection'
import type { Module } from '@/app/navigation'
import { Card } from '@/components/ui'
import { PageHeader } from '@/components/common'
import { EmptyState } from '@/components/feedback'

export function ModulePage({ module, detail = false }: { module: Module; detail?: boolean }) {
  const { status } = useConnection()
  const connected = status === 'Connected'
  return (
    <>
      <PageHeader title={module.title} description={module.description} />
      <Card>
        <EmptyState
          icon={module.icon}
          title={
            detail
              ? 'Detail view unavailable'
              : connected
                ? module.title + ' coming in ' + module.phase
                : 'Connect a runtime'
          }
          description={
            detail
              ? 'This route is reserved for ' + module.phase + '. No resource has been requested.'
              : connected
                ? 'Your connection is verified. This view is not available yet.'
                : 'Configure your runtime in Settings. This view is planned for ' +
                  module.phase +
                  '.'
          }
        >
          {detail ? (
            <Link className="button outline-btn" to={'/' + module.path}>
              <ArrowLeft />
              Back to {module.title}
            </Link>
          ) : (
            !connected && (
              <Link className="button outline-btn" to="/settings">
                Open settings
              </Link>
            )
          )}
        </EmptyState>
      </Card>
    </>
  )
}
