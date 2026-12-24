import { createBrowserRouter, Link, Navigate, useNavigate, useLocation } from 'react-router-dom'
import { FileQuestion } from 'lucide-react'
import { ConsoleLayout } from '@/layouts/console-layout'
import { modules } from './navigation'
import { LoadingState, EmptyState, ErrorState } from '@/components/feedback'
export function PageError() {
  const navigate = useNavigate()
  const location = useLocation()
  return (
    <ErrorState retry={() => void navigate(location, { replace: true, state: location.state })} />
  )
}
const views = {
  tasks: () => import('@/pages/tasks'),
  workers: () => import('@/pages/workers'),
  executions: () => import('@/pages/executions'),
  observability: () => import('@/pages/observability'),
}
export const routes = [
  {
    path: '/',
    Component: ConsoleLayout,
    HydrateFallback: LoadingState,
    children: [
      { index: true, element: <Navigate to="/overview" replace /> },
      { path: 'overview', lazy: () => import('@/pages/overview'), ErrorBoundary: PageError },
      ...modules.flatMap((module) =>
        [false, ...('param' in module ? [true] : [])].map((detail) => ({
          path: module.path + (detail && 'param' in module ? '/:' + module.param : ''),
          ErrorBoundary: PageError,
          lazy: views[module.path],
        })),
      ),
      { path: 'settings', lazy: () => import('@/pages/settings'), ErrorBoundary: PageError },
      {
        path: '*',
        element: (
          <EmptyState
            icon={FileQuestion}
            title="404 · Page not found"
            description="This address does not match a console page."
          >
            <Link to="/overview" className="button outline-btn">
              Back to Overview
            </Link>
          </EmptyState>
        ),
      },
    ],
  },
]
export function makeRouter() {
  return createBrowserRouter(routes)
}
