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

  it('marks 30m ban readback and post-30m status monitoring distinctly from status transitions', async () => {
    const user = userEvent.setup()
    const deadChecksPage: DispatcherChannelSyncLogPage = {
      page: 1,
      page_size: 20,
      total: 5,
      downstreams: ['noahgrape'],
      summary: {
        total_delta_quota: 0,
        failed_count: 0,
        dead_count: 1,
      },
      items: [
        {
          ...sampleChannelPage.items[0],
          id: 1001,
          remote_channel_id: 401,
          remote_channel_name: 'ch-transition',
          event: 'marked_dead',
          remote_status: 2,
          ban_reason: '[手动禁用]',
          ban_time: 1700000000,
          synced_at: 1700000060,
        },
        {
          ...sampleChannelPage.items[0],
          id: 1002,
          remote_channel_id: 402,
          remote_channel_name: 'ch-ban-recheck',
          event: 'ban_recheck',
          remote_status: 2,
          ban_reason: '[手动禁用]',
          ban_time: 1700000000,
          synced_at: 1700000600,
        },
        {
          ...sampleChannelPage.items[0],
          id: 1003,
          remote_channel_id: 403,
          remote_channel_name: 'ch-post-monitor',
          event: 'post_ban_monitor',
          remote_status: 2,
          ban_reason: '[手动禁用]',
          ban_time: 1700000000,
          synced_at: 1700003600,
        },
        {
          ...sampleChannelPage.items[0],
          id: 1004,
          remote_channel_id: 404,
          remote_channel_name: 'ch-settled',
          event: 'settled',
          remote_status: 2,
          ban_reason: '[手动禁用]',
          ban_time: 1700000000,
          synced_at: 1700003600,
        },
        {
          ...sampleChannelPage.items[0],
          id: 1005,
          remote_channel_id: 405,
          remote_channel_name: 'ch-legacy-30m-delta',
          event: 'quota_changed',
          remote_status: 3,
          ban_reason: '[自动禁用]',
          ban_time: 1700000000,
          synced_at: 1700000900,
        },
      ],
    }

    get.mockResolvedValue({
      data: { success: true, message: '', data: deadChecksPage },
    })

    renderViewer()

    expect(await screen.findByText('ch-ban-recheck')).toBeTruthy()

    const transitionRow = screen.getByText('ch-transition').closest('tr')
    expect(transitionRow?.textContent).toContain('Marked disabled')
    expect(transitionRow?.textContent).not.toContain('30m ban readback')
    expect(transitionRow?.textContent).not.toContain('Post-30m status monitor')

    const recheckRow = screen.getByText('ch-ban-recheck').closest('tr')
    expect(recheckRow?.textContent).toContain('30m ban readback')

    const monitorRow = screen.getByText('ch-post-monitor').closest('tr')
    expect(monitorRow?.textContent).toContain('Post-30m status monitor')

    const settledRow = screen.getByText('ch-settled').closest('tr')
    expect(settledRow?.textContent).toContain('Settled')
    expect(settledRow?.textContent).toContain('Post-30m status monitor')

    const legacy30mRow = screen.getByText('ch-legacy-30m-delta').closest('tr')
    expect(legacy30mRow?.textContent).toContain('Usage changed')
    expect(legacy30mRow?.textContent).toContain('30m ban readback')

    await user.selectOptions(screen.getByLabelText('Event'), 'ban_recheck')
    await waitFor(() => {
      expect(get).toHaveBeenCalledWith(
        '/api/dispatcher/channel-sync-logs',
        expect.objectContaining({
          params: expect.objectContaining({ event: 'ban_recheck' }),
        })
      )
    })

    await user.selectOptions(screen.getByLabelText('Event'), 'post_ban_monitor')
    await waitFor(() => {
      expect(get).toHaveBeenCalledWith(
        '/api/dispatcher/channel-sync-logs',
        expect.objectContaining({
          params: expect.objectContaining({ event: 'post_ban_monitor' }),
        })
      )
    })
  })

  it('expands serialized sync details JSON inside the detail dialog', async () => {
    const user = userEvent.setup()
    const withDetailsPage: DispatcherChannelSyncLogPage = {
      ...sampleChannelPage,
      items: [
        {
          ...sampleChannelPage.items[0],
          details: JSON.stringify({
            sync_phase: 'dead_settlement',
            remote_channel: {
              id: 305,
              response_time: 420,
              other_info: { operator: 'ops-bot' },
            },
            security_gateway_summary: {
              ok: true,
              item: { phase: 'disabled_retained', last_error: 'gw_timeout' },
            },
          }),
        },
      ],
    }
    get.mockResolvedValueOnce({
      data: { success: true, message: '', data: withDetailsPage },
    })

    renderViewer()
    expect(await screen.findByText('mang-alice-305')).toBeTruthy()

    await user.click(screen.getByRole('button', { name: 'View' }))
    expect(
      await screen.findByText('Downstream channel sync details')
    ).toBeTruthy()

    const pre = document.querySelector('pre')
    expect(pre).not.toBeNull()
    const parsed = JSON.parse(pre?.textContent ?? '{}') as {
      details?: {
        sync_phase?: string
        remote_channel?: {
          response_time?: number
          other_info?: { operator?: string }
        }
        security_gateway_summary?: { item?: { last_error?: string } }
      }
    }
    expect(parsed.details?.sync_phase).toBe('dead_settlement')
    expect(parsed.details?.remote_channel?.response_time).toBe(420)
    expect(parsed.details?.remote_channel?.other_info?.operator).toBe('ops-bot')
    expect(parsed.details?.security_gateway_summary?.item?.last_error).toBe(
      'gw_timeout'
    )
  })
})
