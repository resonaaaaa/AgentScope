import { createContext, useContext, useLayoutEffect, useState, type ReactNode } from 'react'
import { zhCN } from './zh-CN'

type Locale = 'en' | 'zh-CN'
type Message = keyof typeof zhCN
const key = 'console.language'
function initialLocale(): Locale {
  try {
    const saved = localStorage.getItem(key)
    if (saved === 'zh-CN' || saved === 'en') return saved
  } catch {
    /* Browser storage may be disabled. */
  }
  return /^zh(?:-|$)/i.test(navigator.language) ? 'zh-CN' : 'en'
}

function translator(locale: Locale) {
  function label(message: string) {
    return locale === 'zh-CN' && Object.hasOwn(zhCN, message) ? zhCN[message as Message] : message
  }
  function tr(message: Message, values?: Record<string, string | number>) {
    const text = label(message)
    return values
      ? text.replace(/\{(\w+)\}/g, (match, key: string) => String(values[key] ?? match))
      : text
  }
  return { locale, tr, label }
}
function usePreferences() {
  const [locale, set] = useState(initialLocale)
  const [persistent, setPersistent] = useState(true)
  function setLocale(next: Locale) {
    set(next)
    try {
      localStorage.setItem(key, next)
      setPersistent(true)
    } catch {
      setPersistent(false)
    }
  }
  useLayoutEffect(() => {
    document.documentElement.lang = locale
    document.title = translator(locale).tr('AgentScope Console')
  }, [locale])
  return { ...translator(locale), setLocale, persistent }
}
const Language = createContext<ReturnType<typeof usePreferences>>({
  ...translator('en'),
  persistent: true,
  setLocale: () => {},
})
export function LanguageProvider({ children }: { children: ReactNode }) {
  const preferences = usePreferences()
  return <Language.Provider value={preferences}>{children}</Language.Provider>
}
export const useLocale = () => useContext(Language)
