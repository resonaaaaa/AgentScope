import { useLocale } from '@/i18n'
import { ChartNoAxesColumn, CircleAlert, type LucideIcon } from 'lucide-react'
import { Button, Card, Skeleton } from '@/components/ui'
import type { ReactNode } from 'react'
export function LoadingState() {
  const { tr } = useLocale()
  return (
    <div role="status" className="space-y-4">
      <span className="sr-only">{tr('Loading page')}</span>
      <Skeleton className="w-52 h-9" />
      <Skeleton className="h-56" />
    </div>
  )
}
export function EmptyState({
  icon: Icon = ChartNoAxesColumn,
  title,
  description,
  children,
}: {
  icon?: LucideIcon
  title: string
  description: string
  children?: ReactNode
}) {
  return (
    <div className="empty">
      <span className="empty-icon">
        <Icon size={23} aria-hidden />
      </span>
      <h3>{title}</h3>
      <p>{description}</p>
      {children}
    </div>
  )
}
export function ErrorState({ retry }: { retry: () => void }) {
  const { tr } = useLocale()
  return (
    <Card role="alert">
      <EmptyState
        icon={CircleAlert}
        title={tr('This page could not load')}
        description={tr('Try again or open Settings to check your connection.')}
      >
        <Button variant="outline" onClick={retry}>
          {tr('Try again')}
        </Button>
      </EmptyState>
    </Card>
  )
}
