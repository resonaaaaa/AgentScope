import { useState } from 'react'
import { Link, NavLink, Outlet, useLocation, useNavigation } from 'react-router-dom'
import { LoadingState } from '@/components/feedback'
import { ChevronRight, Moon, PanelLeft, Sun } from 'lucide-react'
import { navigation } from '@/app/navigation'
import { useConnection } from '@/app/connection'
import { Button, Dialog, DialogContent, Tooltip, TooltipProvider, Toaster } from '@/components/ui'
import { useTheme } from '@/hooks/use-theme'

function Sidebar({ close }: { close?: () => void }) {
  return (
    <div className="rail">
      <Link className="brand" to="/overview" onClick={close}>
        <svg aria-hidden width="32" height="32" viewBox="0 0 32 32" fill="none">
          <path d="M16 2 30 10 16 18 2 10Z" fill="#a49aff" />
          <path d="m2 16 4.7-2.7L16 18.6l9.3-5.3L30 16l-14 8Z" fill="#8376fd" />
          <path d="m2 22 4.7-2.7L16 24.6l9.3-5.3L30 22l-14 8Z" fill="#6454ee" />
        </svg>
        AgentScope
      </Link>
      <nav aria-label="Main">
        <span className="group-label">Workspace</span>
        {navigation.map(({ path, title, icon: Icon }) => (
          <NavLink key={path} to={'/' + path} onClick={close} className="nav-link">
            <Icon size={18} />
            {title}
          </NavLink>
        ))}
      </nav>
    </div>
  )
}
export function ConsoleLayout() {
  const { pathname } = useLocation()
  const { state } = useNavigation()
  const current = navigation.find((n) => n.path === pathname.split('/')[1])
  const { status } = useConnection()
  const { theme, toggle } = useTheme()
  const [mobile, setMobile] = useState(false)
  const [compact, setCompact] = useState(false)
  const switchTo = theme === 'dark' ? 'light' : 'dark'
  return (
    <TooltipProvider delayDuration={300}>
      <div className={compact ? 'shell compact' : 'shell'}>
        <a href="#content" className="sr-only focus:not-sr-only focus:fixed focus:z-50">
          Skip to content
        </a>
        <aside className="desktop-rail">
          <Sidebar />
        </aside>
        <div className="workspace">
          <header className="topbar">
            <Dialog.Root open={mobile} onOpenChange={setMobile}>
              <Dialog.Trigger asChild>
                <Button
                  className="mobile-menu"
                  size="icon"
                  variant="ghost"
                  aria-label="Open navigation"
                >
                  <PanelLeft />
                </Button>
              </Dialog.Trigger>
              <DialogContent className="drawer" aria-describedby={undefined}>
                <Dialog.Title className="sr-only">Navigation</Dialog.Title>
                <Sidebar close={() => setMobile(false)} />
              </DialogContent>
            </Dialog.Root>
            <Button
              size="icon"
              variant="ghost"
              className="desktop-toggle"
              aria-label="Toggle sidebar"
              aria-expanded={!compact}
              onClick={() => setCompact(!compact)}
            >
              <PanelLeft />
            </Button>
            <span className="crumb">
              <span>Console</span>
              <ChevronRight size={14} />
              {current?.title ?? 'Not found'}
            </span>
            <Link
              className="connection-link"
              to="/settings"
              aria-label={'Runtime settings: ' + status}
            >
              <span className={'dot ' + status} />
              {status}
            </Link>
            <span className="divider" />
            <Tooltip label={'Switch to ' + switchTo + ' mode'}>
              <Button
                size="icon"
                variant="ghost"
                onClick={toggle}
                aria-label={'Switch to ' + switchTo + ' mode'}
              >
                {theme === 'dark' ? <Sun /> : <Moon />}
              </Button>
            </Tooltip>
          </header>
          <main id="content" tabIndex={-1}>
            {state === 'loading' ? <LoadingState /> : <Outlet />}
          </main>
        </div>
        <Toaster theme={theme} position="bottom-right" />
      </div>
    </TooltipProvider>
  )
}
