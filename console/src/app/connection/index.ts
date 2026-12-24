// Navigation-only interim state until the connection controller is mounted.
export function useConnection() {
  return { status: 'Disconnected' as string, address: window.location.origin }
}
