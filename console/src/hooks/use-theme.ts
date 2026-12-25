import { useState } from 'react'
export function useTheme() {
  const [theme, set] = useState(() =>
    document.documentElement.classList.contains('dark') ? ('dark' as const) : ('light' as const),
  )
  function toggle() {
    const next = theme === 'dark' ? 'light' : 'dark'
    document.documentElement.classList.toggle('dark', next === 'dark')
    set(next)
    try {
      localStorage.setItem('console.theme', next)
    } catch {
      /* Keep the in-memory choice. */
    }
  }
  return { theme, toggle }
}
