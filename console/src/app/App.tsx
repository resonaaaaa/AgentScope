import { BrowserRouter } from 'react-router-dom'
import { ConsoleLayout } from '@/layouts/console-layout'
export function App() {
  return (
    <BrowserRouter>
      <ConsoleLayout />
    </BrowserRouter>
  )
}
