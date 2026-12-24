declare const __DEV_PROXY__: string | null
export type Target = {
  address: string
  origin: string
  mode: 'Same origin' | 'Local proxy' | 'Direct'
}
export function normalizeAddress(value: string) {
  const raw = value.trim()
  if (!/^https?:\/\/[^/?#@\\\s]+\/?$/i.test(raw)) return
  try {
    const url = new URL(raw)
    if (
      url.protocol === 'http:' &&
      !/^(?:localhost|127(?:\.\d{1,3}){3}|\[::1\])$/.test(url.hostname)
    )
      return
    return url.origin
  } catch {
    return
  }
}
export function resolveTarget(
  input: string,
  origin = location.origin,
  proxy = __DEV_PROXY__,
): Target | undefined {
  const address = input === origin ? origin : normalizeAddress(input)
  if (!address) return
  if (proxy && (address === proxy || address === origin))
    return { address, origin, mode: 'Local proxy' }
  if (address === origin) return { address, origin, mode: 'Same origin' }
  return { address, origin: address, mode: 'Direct' }
}
export const defaultAddress = () => __DEV_PROXY__ ?? location.origin
export function loadAddress() {
  try {
    return normalizeAddress(localStorage.getItem('console.address') ?? '') ?? defaultAddress()
  } catch {
    return defaultAddress()
  }
}
export function saveAddress(address: string) {
  if (!normalizeAddress(address)) return false
  try {
    localStorage.setItem('console.address', address)
    return true
  } catch {
    return false
  }
}
export function effectiveTarget(target: Target) {
  return target.mode === 'Local proxy' ? (__DEV_PROXY__ ?? target.origin) : target.origin
}
