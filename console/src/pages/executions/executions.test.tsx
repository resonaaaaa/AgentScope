import { describe, expect, it, vi } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { QueryClientProvider } from '@tanstack/react-query'
import { LanguageProvider } from '@/i18n'
import { createQueryClient } from '@/app/query-client'
import { ConnectionContext } from '@/app/connection'
import { ConnectionController } from '@/app/connection/controller'
import { Component as ExecutionsPage } from './index'

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json', 'X-Request-ID': 'req-exec-test' },
  })
}

const taskID = '01950000-0000-7000-8000-000000000010'
const att1ID = '01950000-0000-7000-8000-000000000011'
const att2ID = '01950000-0000-7000-8000-000000000012'
const cpID = '01950000-0000-7000-8000-000000000013'
const effID = '01950000-0000-7000-8000-000000000014'

async function renderExecutions(initialEntry: string) {
  const qc = createQueryClient()
  const ownerProbe = vi.fn().mockResolvedValue({ requestID: 'req-owner' })
  const ctrl = new ConnectionController(qc, 'http://127.0.0.1:8080', ownerProbe)
  await ctrl.test('owner-tok')

  return render(
    <LanguageProvider>
      <QueryClientProvider client={qc}>
        <ConnectionContext.Provider value={ctrl}>
          <MemoryRouter initialEntries={[initialEntry]}>
            <Routes>
              <Route path="/executions" element={<ExecutionsPage />} />
              <Route path="/executions/:taskID" element={<ExecutionsPage />} />
              <Route path="/executions/:taskID/attempts/:attemptID" element={<ExecutionsPage />} />
            </Routes>
          </MemoryRouter>
        </ConnectionContext.Provider>
      </QueryClientProvider>
    </LanguageProvider>,
  )
}

describe('Execution Explorer', () => {
  it('displays task summary, attempts, calls/events navigation, checkpoints, effects and preview error', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = String(input)
      if (url.endsWith(`/v1/tasks/${taskID}/execution`)) {
        return jsonResponse({
          observed_at: '2026-12-25T12:00:00Z',
          task: {
            task_id: taskID,
            agent_type: 'echo',
            agent_version: '1',
            schema_version: '1',
            status: 'succeeded',
            version: 4,
            attempt_count: 2,
            created_at: '2026-12-25T11:58:00Z',
            updated_at: '2026-12-25T12:00:00Z',
            trace_id: '4bf92f3577b34da6a3ce929d0e0e4736',
          },
          attempts: [
            {
              attempt_id: att1ID,
              attempt_number: 1,
              status: 'lost',
              worker_id: 'worker-1',
              run_id: 'run-1',
              created_at: '2026-12-25T11:58:10Z',
              error_code: 'lease_expired',
            },
            {
              attempt_id: att2ID,
              attempt_number: 2,
              status: 'succeeded',
              worker_id: 'worker-2',
              run_id: 'run-2',
              created_at: '2026-12-25T11:59:00Z',
              resume_checkpoint_id: cpID,
              resumed_at: '2026-12-25T11:59:02Z',
              trace_id: 'abcdef0123456789abcdef0123456789',
            },
          ],
        })
      }
      if (url.includes(`/attempts/${att2ID}/run/calls`)) {
        return jsonResponse({
          run_id: 'run-2',
          through_sequence: '4',
          calls: [
            {
              kind: 'model',
              status: 'succeeded',
              start_sequence: '2',
              end_sequence: '3',
              started_at: '2026-12-25T11:59:03Z',
              finished_at: '2026-12-25T11:59:04Z',
              declarations: 1,
              stream: true,
              frame_count: 2,
              frame_sequences: ['2', '3'],
            },
          ],
        })
      }
      if (url.includes(`/attempts/${att2ID}/run/events`)) {
        return jsonResponse({
          run_id: 'run-2',
          through_sequence: '4',
          events: [
            {
              sequence: '2',
              event_id: 'ev-2',
              kind: 'model_call_started',
              at: '2026-12-25T11:59:03Z',
              payload_bytes: 120,
              call_start_sequence: '2',
              call_kind: 'model',
            },
          ],
        })
      }
      if (url.includes(`/attempts/${att2ID}/run`)) {
        return jsonResponse({
          observed_at: '2026-12-25T12:00:00Z',
          attempt_id: att2ID,
          run_id: 'run-2',
          recording_state: 'complete',
          through_sequence: '4',
          run: {
            run_id: 'run-2',
            recording_version: 3,
            started_at: '2026-12-25T11:59:02Z',
            finished_at: '2026-12-25T11:59:05Z',
            status: 'succeeded',
            complete: true,
            missing_run_end: false,
            last_sequence: '4',
          },
          inspect: {
            model_calls: 1,
            tool_calls: 0,
            pending: 0,
            failures: 0,
            business_failures: 0,
          },
          usage: {
            status: 'complete',
            confirmed_tokens: 42,
            observed_tokens: 0,
            missing_calls: 0,
            invalid: false,
            calls: [],
          },
        })
      }
      if (url.endsWith(`/checkpoints/${cpID}`)) {
        return jsonResponse({
          checkpoint_id: cpID,
          task_id: taskID,
          attempt_id: att1ID,
          sequence: 1,
          agent_type: 'echo',
          agent_version: '1',
          schema_version: '1',
          state_bytes: 64,
          created_at: '2026-12-25T11:58:20Z',
        })
      }
      if (url.includes(`/checkpoints?`)) {
        return jsonResponse({
          checkpoints: [
            {
              checkpoint_id: cpID,
              task_id: taskID,
              attempt_id: att1ID,
              sequence: 1,
              agent_type: 'echo',
              agent_version: '1',
              schema_version: '1',
              state_bytes: 64,
              created_at: '2026-12-25T11:58:20Z',
            },
          ],
        })
      }
      if (url.includes(`/effects/${effID}/accesses`)) {
        return jsonResponse({
          accesses: [
            {
              access_seq: '1',
              task_id: taskID,
              attempt_id: att1ID,
              effect_id: effID,
              action: 'record',
              outcome: 'created',
              created_at: '2026-12-25T11:58:15Z',
            },
            {
              access_seq: '2',
              task_id: taskID,
              attempt_id: att2ID,
              effect_id: effID,
              action: 'lookup',
              outcome: 'hit',
              created_at: '2026-12-25T11:59:03Z',
            },
          ],
          access_history_started_at: '2026-12-25T11:00:00Z',
        })
      }
      if (url.includes(`/effects?`)) {
        return jsonResponse({
          effects: [
            {
              effect_id: effID,
              task_id: taskID,
              business_key_preview: 'charge:order-42',
              attempt_id: att1ID,
              created_at: '2026-12-25T11:58:15Z',
              status: 'recorded',
              output_bytes: 32,
            },
          ],
          access_history_started_at: '2026-12-25T11:00:00Z',
        })
      }
      if (url.endsWith(`/execution/preview`) && init?.method === 'POST') {
        return jsonResponse({ error: 'preview_disabled' }, 403)
      }
      return jsonResponse({ error: 'not_found' }, 404)
    })

    await renderExecutions(`/executions/${taskID}`)
    expect(await screen.findByText(/4bf92f3577b3/)).toBeInTheDocument()
    expect(await screen.findByText(/abcdef012345/)).toBeInTheDocument()
    expect(await screen.findByText('42')).toBeInTheDocument()

    // Jump from call to event tab.
    const jumpBtn = await screen.findByRole('button', { name: /Jump to event/i })
    fireEvent.click(jumpBtn)
    expect(await screen.findByText('model_call_started')).toBeInTheDocument()

    // Switch to Effect Journal, inspect accesses and test preview disabled handling.
    fireEvent.click(screen.getByRole('tab', { name: /Effect Journal/i }))
    expect(await screen.findByText('charge:order-42')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: /View accesses/i }))
    expect(await screen.findByText('#2')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /Preview output/i }))
    expect(await screen.findByText(/preview_disabled/i)).toBeInTheDocument()
    fetchMock.mockRestore()
  })
})
