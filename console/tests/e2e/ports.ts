// Shift the entire test stack together on hosts with reserved TCP ranges.
const offset = Number(process.env.CONSOLE_E2E_PORT_OFFSET ?? 0)
if (!Number.isInteger(offset) || offset < 0 || offset > 65535 - 8080) {
  throw new Error('Invalid CONSOLE_E2E_PORT_OFFSET')
}
export const devPort = 5173 + offset
export const previewPort = 4173 + offset
export const runtimePort = 8080 + offset
export const origin = (port: number) => 'http://127.0.0.1:' + port
export const dev = origin(devPort)
export const preview = origin(previewPort)
export const runtime = origin(runtimePort)
