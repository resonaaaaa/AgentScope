import { ArrowRight, ArrowUpRight, Globe2 } from 'lucide-react'
import { Link } from 'react-router-dom'
import { modules } from '@/app/navigation'
import { useConnection } from '@/app/connection'
import { PageHeader, StatusBadge } from '@/components/common'
import { EmptyState } from '@/components/feedback'
import { Card } from '@/components/ui'
import { RuntimeArt } from './runtime-art'

export function Component() {
  const { status, address } = useConnection()
  const offline = status === 'Disconnected'
  const ready = status === 'Connected'
  return (
    <>
      <PageHeader title="Overview" description="Your AgentScope runtime at a glance." />
      <Card className="hero">
        <RuntimeArt />
        <div className="hero-copy">
          <div className="flex items-center flex-wrap gap-3">
            <h2>Runtime connection</h2>
            <StatusBadge status={status} />
          </div>
          <p className="endpoint">
            <Globe2 size={15} />
            <code>{address}</code>
          </p>
          <Link className="button primary" to="/settings">
            {ready ? 'Manage connection' : 'Configure connection'}
            <ArrowRight />
          </Link>
        </div>
      </Card>
      <section className="section">
        <h2>Quick access</h2>
        <div className="shortcuts">
          {modules.map(({ title, description, icon: Icon, color, path }) => (
            <Link key={path} className="card shortcut" to={'/' + path}>
              <span className={'tile ' + color}>
                <Icon size={20} />
              </span>
              <ArrowUpRight className="arrow" size={17} />
              <h3>{title}</h3>
              <p>{description}</p>
            </Link>
          ))}
        </div>
      </section>
      <section className="section">
        <h2>Runtime statistics</h2>
        <Card>
          <EmptyState
            title={
              ready
                ? 'Statistics unavailable'
                : offline
                  ? 'No runtime connected'
                  : 'Statistics unavailable'
            }
            description={
              ready
                ? 'Runtime-wide metrics are not available in this release.'
                : offline
                  ? 'Configure a connection to verify access. Runtime metrics are coming in a later release.'
                  : 'Open Settings to check the connection.'
            }
          />
        </Card>
      </section>
    </>
  )
}
