import { RouterProvider } from 'react-router-dom'
import { makeRouter } from './router'
import { Providers } from './providers'
const router = makeRouter()
export function App() {
  return (
    <Providers>
      <RouterProvider router={router} />
    </Providers>
  )
}
