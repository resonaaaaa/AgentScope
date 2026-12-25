import { useLocale } from '@/i18n'
import { Link } from 'react-router-dom'
import { ArrowLeft } from 'lucide-react'
import { useConnection } from '@/app/connection'
import type { Module } from '@/app/navigation'
import { Card } from '@/components/ui'
import { PageHeader } from '@/components/common'
import { EmptyState } from '@/components/feedback'

export function ModulePage({ module, detail = false }: { module: Module; detail?: boolean }) {
  const { tr } = useLocale()
  const { status } = useConnection()
  const connected = status === 'Connected'
  return (
    <>
      <PageHeader title={tr(module.title)} description={tr(module.description)} />
      <Card>
        <EmptyState
          icon={module.icon}
          title={
            detail
              ? tr('Detail view unavailable')
              : connected
                ? tr('{name} coming in {phase}', { name: tr(module.title), phase: module.phase })
                : tr('Connect a runtime')
          }
          description={
            detail
              ? tr('This route is reserved for {phase}. No resource has been requested.', {
                  phase: module.phase,
                })
              : connected
                ? tr('Your connection is verified. This view is not available yet.')
                : tr('Configure your runtime in Settings. This view is planned for {phase}.', {
                    phase: module.phase,
                  })
          }
        >
          {detail ? (
            <Link className="button outline-btn" to={'/' + module.path}>
              <ArrowLeft />
              {tr('Back to {name}', { name: tr(module.title) })}
            </Link>
          ) : (
            !connected && (
              <Link className="button outline-btn" to="/settings">
                {tr('Open settings')}
              </Link>
            )
          )}
        </EmptyState>
      </Card>
    </>
  )
}
