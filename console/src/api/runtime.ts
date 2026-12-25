import { getJSON, type Transport } from './client'
import { ownerProbeSchema, type ProbeResult } from './types'
export async function probeOwner(transport: Transport): Promise<ProbeResult> {
  const { requestID } = await getJSON(transport, '/tasks?limit=1', ownerProbeSchema)
  return { requestID }
}
