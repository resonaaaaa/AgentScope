import { z } from 'zod'
export const ownerProbeSchema = z.object({
  tasks: z.array(z.object({ task_id: z.string().min(1), status: z.string().min(1) })),
  next_cursor: z.string().optional(),
})
export type OwnerProbeDTO = z.infer<typeof ownerProbeSchema>
export interface ProbeResult {
  requestID?: string
}
