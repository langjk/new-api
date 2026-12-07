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
import { cleanup, render, screen, waitFor } from '@testing-library/react'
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

  it('renders push log entries, opens details dialog with parsed JSON, and applies filters', async () => {
    const user = userEvent.setup()
    renderViewer()

    expect(await screen.findByText('prod-openai-42')).toBeTruthy()
    expect(screen.getByText('mang-alice-501')).toBeTruthy()
    expect(screen.getByText('downstream rejected creation')).toBeTruthy()

    const viewButtons = screen.getAllByRole('button', { name: 'View' })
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
