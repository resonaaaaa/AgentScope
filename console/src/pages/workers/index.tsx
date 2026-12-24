import { modules } from '@/app/navigation'
import { ModulePage } from '../module'
import { useParams } from 'react-router-dom'
export function Component() {
  const params = useParams()
  return <ModulePage module={modules[1]} detail={Boolean(params.workerID)} />
}
