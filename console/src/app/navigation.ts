import { LayoutDashboard, ListChecks, Server, Workflow, Activity, Settings2 } from 'lucide-react'
export const modules = [
  {
    path: 'tasks',
    title: 'Tasks',
    icon: ListChecks,
    description: 'Review task status and history.',
    phase: 'M5.2',
    param: 'taskID',
    color: 'violet',
  },
  {
    path: 'workers',
    title: 'Workers',
    icon: Server,
    description: 'Monitor worker availability.',
    phase: 'M5.3',
    param: 'workerID',
    color: 'blue',
  },
  {
    path: 'executions',
    title: 'Executions',
    icon: Workflow,
    description: 'Explore task execution history, runs, checkpoints and effects.',
    phase: 'M5.4',
    param: 'taskID',
    color: 'teal',
  },
  {
    path: 'observability',
    title: 'Observability',
    icon: Activity,
    description: 'Explore metrics and traces.',
    phase: 'M5.5',
    color: 'orange',
  },
] as const
export type Module = (typeof modules)[number]
export const navigation = [
  { path: 'overview', title: 'Overview', icon: LayoutDashboard },
  ...modules,
  { path: 'settings', title: 'Settings', icon: Settings2 },
]
