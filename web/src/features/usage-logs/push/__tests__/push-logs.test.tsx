/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import type { DispatcherPushLogPage } from '@/features/system-settings/operations/dispatcher-api'

import { PushLogsViewer } from '../components/push-logs-viewer'

const { get } = vi.hoisted(() => ({
  get: vi.fn(),
}))

vi.mock('@/lib/api', () => ({ api: { get } }))
vi.mock('@/lib/format', () => ({
  formatNumber: (v: number) => String(v),
}))
vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, opts?: Record<string, unknown>) => {
      if (!opts) return key
      return key.replaceAll(/\{\{(\w+)\}\}/g, (_, k) => String(opts[k] ?? ''))
    },
    i18n: { resolvedLanguage: 'en', language: 'en' },
  }),
}))

const samplePushPage: DispatcherPushLogPage = {
  page: 1,
  page_size: 20,
  total: 2,
  downstreams: ['noahgrape', 'man'],
  creator_usernames: ['alice', 'sub-alice', 'bob'],
  creator_parents: { 'sub-alice': 'alice' },
  summary: {
    success_count: 1,
    retry_count: 0,
    failed_count: 1,
  },
  items: [
    {
      id: 701,
      pushed_at: 1700001000,
      trigger_source: 'manual',
      action: 'create',
      event: 'created',
      status: 'success',
      stage: '保存下游渠道 ID',
      channel_id: 42,
      channel_name: 'prod-openai-42',
      downstream: 'noahgrape',
      downstream_group: 'gpt4',
      remote_channel_id: 501,
      remote_channel_name: 'mang-alice-501',
      attempt: 1,
      http_status: 200,
      duration_ms: 145,
      node_name: 'master-1',
      error_message: '',
      details: JSON.stringify({
        request: { channel: { name: 'mang-alice-501', key: '[REDACTED]' } },
        response: { ok: true, http_status: 200 },
      }),
    },
    {
      id: 702,
      pushed_at: 1700001050,
      trigger_source: 'scheduled',
      action: 'create',
      event: 'exhausted',
      status: 'failed',
      stage: '创建被拒绝',
      channel_id: 43,
      channel_name: 'prod-openai-43',
      downstream: 'man',
      downstream_group: 'azure',
      remote_channel_id: 0,
      remote_channel_name: '',
      attempt: 3,
      http_status: 400,
      duration_ms: 82,
      node_name: 'master-1',
      error_message: 'downstream rejected creation',
    },
  ],
}

function renderViewer() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <PushLogsViewer />
    </QueryClientProvider>
  )
}

describe('PushLogsViewer', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    get.mockResolvedValue({
      data: { success: true, message: '', data: samplePushPage },
    })
  })

  afterEach(() => {
    cleanup()
  })

  it('renders push log entries, defaults to today, opens details dialog with parsed JSON, and applies filters', async () => {
    const user = userEvent.setup()
    renderViewer()

    expect(await screen.findByText('prod-openai-42')).toBeTruthy()
    expect(screen.getByText('mang-alice-501')).toBeTruthy()
    expect(screen.getByText('downstream rejected creation')).toBeTruthy()

    const initialParams = get.mock.calls[0]?.[1]?.params as Record<
      string,
      unknown
    >
    expect(initialParams.start_timestamp).toEqual(expect.any(Number))
    expect(initialParams.end_timestamp).toEqual(expect.any(Number))
    expect(screen.getByRole('button', { name: 'Reset' })).toBeDisabled()

    const viewButtons = within(screen.getByRole('table')).getAllByRole(
      'button',
      { name: 'View' }
    )
    await user.click(viewButtons[0])
    expect(await screen.findByText('Push log details')).toBeTruthy()
    expect(screen.getByText(/\[REDACTED\]/)).toBeTruthy()
    await user.click(screen.getAllByRole('button', { name: 'Close' })[0])

    await user.selectOptions(screen.getByLabelText('Downstream site'), 'man')
    await waitFor(() => {
      expect(get).toHaveBeenCalledWith(
        '/api/dispatcher/push-logs',
        expect.objectContaining({
          params: expect.objectContaining({
            downstream: 'man',
            p: 1,
            page_size: 20,
          }),
        })
      )
    })

    await user.selectOptions(screen.getByLabelText('Push action'), 'repush')
    await waitFor(() => {
      expect(get).toHaveBeenCalledWith(
        '/api/dispatcher/push-logs',
        expect.objectContaining({
          params: expect.objectContaining({
            action: 'repush',
            downstream: 'man',
          }),
        })
      )
    })

    await user.selectOptions(screen.getByLabelText('Primary vendor'), 'alice')
    await waitFor(() => {
      expect(get).toHaveBeenCalledWith(
        '/api/dispatcher/push-logs',
        expect.objectContaining({
          params: expect.objectContaining({
            creator_parent_username: 'alice',
          }),
        })
      )
    })

    await user.selectOptions(
      screen.getByLabelText('Secondary vendor'),
      'sub-alice'
    )
    await waitFor(() => {
      expect(get).toHaveBeenCalledWith(
        '/api/dispatcher/push-logs',
        expect.objectContaining({
          params: expect.objectContaining({
            creator_parent_username: 'alice',
            creator_username: 'sub-alice',
          }),
        })
      )
    })

    // Expand advanced filters for trigger source and downstream group
    await user.click(screen.getByRole('button', { name: /Expand/ }))
    await user.selectOptions(screen.getByLabelText('Trigger'), 'manual')
    await waitFor(() => {
      expect(get).toHaveBeenCalledWith(
        '/api/dispatcher/push-logs',
        expect.objectContaining({
          params: expect.objectContaining({
            trigger_source: 'manual',
          }),
        })
      )
    })

    await user.type(screen.getByLabelText('Downstream group'), 'gpt4')
    await user.click(screen.getByRole('button', { name: 'Search' }))
    await waitFor(() => {
      expect(get).toHaveBeenCalledWith(
        '/api/dispatcher/push-logs',
        expect.objectContaining({
          params: expect.objectContaining({
            downstream_group: 'gpt4',
          }),
        })
      )
    })

    // Change time range via preset and reset back to today
    await user.click(
      screen.getByRole('button', { name: /^\d{4}-\d{2}-\d{2} / })
    )
    await user.click(screen.getByRole('button', { name: '7 Days' }))
    await waitFor(() => {
      const lastParams = get.mock.calls.at(-1)?.[1]?.params as Record<
        string,
        unknown
      >
      expect(lastParams.start_timestamp).not.toBe(initialParams.start_timestamp)
    })

    await user.click(screen.getByRole('button', { name: 'Reset' }))
    await waitFor(() => {
      const lastCall = get.mock.calls.at(-1)
      expect(lastCall?.[0]).toBe('/api/dispatcher/push-logs')
      expect(lastCall?.[1]).toEqual({
        params: {
          p: 1,
          page_size: 20,
          start_timestamp: initialParams.start_timestamp,
          end_timestamp: initialParams.end_timestamp,
        },
      })
    })
  })

  it('blocks requests and shows alert when end time is before start time', async () => {
    const user = userEvent.setup()
    renderViewer()

    expect(await screen.findByText('prod-openai-42')).toBeTruthy()
    const callsBefore = get.mock.calls.length

    await user.click(
      screen.getByRole('button', { name: /^\d{4}-\d{2}-\d{2} / })
    )
    fireEvent.change(screen.getByLabelText('Start Time'), {
      target: { value: '2026-06-02T10:00:00' },
    })
    fireEvent.change(screen.getByLabelText('End Time'), {
      target: { value: '2026-06-01T10:00:00' },
    })
    await user.click(screen.getByRole('button', { name: 'Confirm' }))

    expect(
      await screen.findByText('End time must be after start time')
    ).toBeTruthy()
    expect(get.mock.calls.length).toBe(callsBefore)
  })

  it('displays error alert and retries when push log request fails', async () => {
    const user = userEvent.setup()
    get.mockRejectedValueOnce(new Error('network down'))
    renderViewer()

    const alerts = await screen.findAllByText('Failed to load push logs')
    expect(alerts.length).toBeGreaterThan(0)

    await user.click(screen.getByRole('button', { name: 'Retry' }))
    expect(await screen.findByText('prod-openai-42')).toBeTruthy()
  })
})
