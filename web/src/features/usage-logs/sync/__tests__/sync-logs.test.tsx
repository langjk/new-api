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

import type {
  DispatcherChannelSyncLogPage,
  DispatcherSyncLogPage,
} from '@/features/system-settings/operations/dispatcher-api'

import { ChannelSyncLogsViewer } from '../components/channel-sync-logs-viewer'

const { get } = vi.hoisted(() => ({
  get: vi.fn(),
}))

vi.mock('@/lib/api', () => ({ api: { get } }))
vi.mock('@/lib/format', () => ({
  formatNumber: (v: number) => String(v),
  formatLogQuota: (v: number) => `$${(v / 500000).toFixed(2)}`,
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

const sampleChannelPage: DispatcherChannelSyncLogPage = {
  page: 1,
  page_size: 20,
  total: 1,
  downstreams: ['noahgrape', 'man'],
  summary: {
    total_delta_quota: 500000,
    failed_count: 0,
    dead_count: 1,
  },
  items: [
    {
      id: 901,
      sync_log_id: 12,
      sync_type: 'usage_sync',
      trigger_source: 'scheduled',
      synced_at: 1700000500,
      channel_id: 42,
      channel_name: 'prod-openai-01',
      downstream: 'noahgrape',
      downstream_group: 'gpt4',
      remote_channel_id: 305,
      remote_channel_name: 'mang-alice-305',
      source_table: 'dispatch',
      status: 'success',
      event: 'marked_dead',
      prev_used_quota: 1000000,
      used_quota: 1500000,
      delta_quota: 500000,
      remote_status: 3,
      ban_reason: 'insufficient_quota',
      ban_time: 1700000490,
      error_message: '',
    },
  ],
}

const sampleRunPage: DispatcherSyncLogPage = {
  page: 1,
  page_size: 10,
  total: 0,
  items: [],
}

function renderViewer() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <ChannelSyncLogsViewer />
    </QueryClientProvider>
  )
}

describe('ChannelSyncLogsViewer', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    get.mockImplementation((url: string) => {
      if (url === '/api/dispatcher/sync-logs') {
        return Promise.resolve({
          data: { success: true, message: '', data: sampleRunPage },
        })
      }
      return Promise.resolve({
        data: { success: true, message: '', data: sampleChannelPage },
      })
    })
  })

  afterEach(() => {
    cleanup()
  })

  it('renders detailed downstream channel sync rows, filters, and opens detail dialog', async () => {
    const user = userEvent.setup()
    renderViewer()

    expect(await screen.findByText('mang-alice-305')).toBeTruthy()
    expect(screen.getByText('prod-openai-01')).toBeTruthy()
    expect(screen.getByText('insufficient_quota')).toBeTruthy()

    await user.click(screen.getByRole('button', { name: 'View' }))
    expect(
      await screen.findByText('Downstream channel sync details')
    ).toBeTruthy()
    expect(screen.getByText('#12')).toBeTruthy()
    await user.click(screen.getAllByRole('button', { name: 'Close' })[0])

    await user.selectOptions(screen.getByLabelText('Downstream site'), 'man')
    await waitFor(() => {
      expect(get).toHaveBeenCalledWith(
        '/api/dispatcher/channel-sync-logs',
        expect.objectContaining({
          params: expect.objectContaining({
            downstream: 'man',
            p: 1,
            page_size: 20,
          }),
        })
      )
    })
  })
})
