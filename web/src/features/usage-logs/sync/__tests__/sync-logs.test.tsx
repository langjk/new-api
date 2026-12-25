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
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import type {
  ChannelSyncLogScope,
  DispatcherChannelSyncLogPage,
  DispatcherSyncLogPage,
} from '@/features/system-settings/operations/dispatcher-api'
import { syncLogsSearchSchema } from '@/routes/_authenticated/usage-logs/sync'
import { useAuthStore } from '@/stores/auth-store'

import { SyncLogs, type SyncLogsProps } from '..'
import { ChannelSyncLogsViewer } from '../components/channel-sync-logs-viewer'

const { get, post } = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
}))

vi.mock('@/lib/api', () => ({ api: { get, post } }))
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
  creator_usernames: ['alice', 'sub-alice', 'bob'],
  creator_parents: { 'sub-alice': 'alice' },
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

function renderViewer(
  scope?: ChannelSyncLogScope,
  props?: {
    initialChannelId?: string
    initialOnlyDelta?: boolean
    onResetSearch?: () => void
  }
) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <ChannelSyncLogsViewer scope={scope} {...props} />
    </QueryClientProvider>
  )
}

// What /api/channel/sync-logs returns to a non-root channel owner.
const ownerChannelPage: DispatcherChannelSyncLogPage = {
  page: 1,
  page_size: 20,
  total: 1,
  downstreams: ['noahgrape'],
  summary: { total_delta_quota: 0, failed_count: 1, dead_count: 0 },
  items: [
    {
      id: 902,
      sync_type: 'usage_sync',
      trigger_source: 'scheduled',
      synced_at: 1700000600,
      channel_id: 42,
      channel_name: 'prod-openai-01',
      downstream: 'noahgrape',
      downstream_group: 'gpt4',
      remote_channel_id: 306,
      source_table: 'dispatch',
      status: 'failed',
      event: 'fetch_failed',
      prev_used_quota: 1000000,
      used_quota: null,
      delta_quota: 0,
      remote_status: null,
      ban_reason: '',
      ban_time: null,
      error_message: 'Failed to fetch downstream channel stats',
    },
  ],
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

  it('renders detailed downstream channel sync rows, defaults to today and usage-changed only, opens status guide and detail dialog, and applies filters', async () => {
    const user = userEvent.setup()
    renderViewer()

    expect(await screen.findByText('mang-alice-305')).toBeTruthy()
    expect(screen.getByText('prod-openai-01')).toBeTruthy()
    expect(screen.getByText('insufficient_quota')).toBeTruthy()

    // Defaults: today range + only_delta=true
    const initialParams = get.mock.calls[0]?.[1]?.params as Record<
      string,
      unknown
    >
    expect(initialParams.only_delta).toBe(true)
    expect(initialParams.start_timestamp).toEqual(expect.any(Number))
    expect(initialParams.end_timestamp).toEqual(expect.any(Number))
    expect(screen.getByRole('button', { name: 'Reset' })).toBeDisabled()

    // Open status guide popover
    await user.click(screen.getByRole('button', { name: 'Status guide' }))
    expect(
      await screen.findByText(
        'Downstream channel usage changed during this sync.'
      )
    ).toBeTruthy()
    expect(
      screen.getByText('Channel is active on the downstream site.')
    ).toBeTruthy()
    await user.keyboard('{Escape}')

    // Toggle Usage changed only off
    await user.click(screen.getByRole('switch', { name: 'Usage changed only' }))
    await waitFor(() => {
      const lastParams = get.mock.calls.at(-1)?.[1]?.params as Record<
        string,
        unknown
      >
      expect(lastParams.only_delta).toBeUndefined()
    })
    expect(screen.getByRole('button', { name: 'Reset' })).toBeEnabled()

    await user.click(
      within(screen.getByRole('table')).getByRole('button', { name: 'View' })
    )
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

    await user.selectOptions(screen.getByLabelText('Downstream status'), '3')
    await waitFor(() => {
      expect(get).toHaveBeenCalledWith(
        '/api/dispatcher/channel-sync-logs',
        expect.objectContaining({
          params: expect.objectContaining({
            remote_status: 3,
          }),
        })
      )
    })

    await user.selectOptions(screen.getByLabelText('Primary vendor'), 'alice')
    await waitFor(() => {
      expect(get).toHaveBeenCalledWith(
        '/api/dispatcher/channel-sync-logs',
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
        '/api/dispatcher/channel-sync-logs',
        expect.objectContaining({
          params: expect.objectContaining({
            creator_parent_username: 'alice',
            creator_username: 'sub-alice',
          }),
        })
      )
    })

    await user.click(screen.getByRole('button', { name: /Expand/ }))
    await user.selectOptions(
      screen.getByLabelText('Sync type'),
      'man_usage_sync'
    )
    await user.selectOptions(screen.getByLabelText('Trigger'), 'manual')
    await user.selectOptions(
      screen.getByLabelText('Record source'),
      'dispatch_history'
    )
    await user.type(screen.getByLabelText('Downstream group'), 'gpt4')
    await user.type(screen.getByLabelText('Sync batch ID'), '12')
    await user.click(screen.getByRole('button', { name: 'Search' }))

    await waitFor(() => {
      expect(get).toHaveBeenCalledWith(
        '/api/dispatcher/channel-sync-logs',
        expect.objectContaining({
          params: expect.objectContaining({
            sync_type: 'man_usage_sync',
            trigger_source: 'manual',
            source_table: 'dispatch_history',
            downstream_group: 'gpt4',
            sync_log_id: 12,
          }),
        })
      )
    })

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
      const lastParams = get.mock.calls.at(-1)?.[1]?.params as Record<
        string,
        unknown
      >
      expect(lastParams).toEqual({
        p: 1,
        page_size: 20,
        only_delta: true,
        start_timestamp: initialParams.start_timestamp,
        end_timestamp: initialParams.end_timestamp,
      })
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

    await user.click(
      within(screen.getByRole('table')).getByRole('button', { name: 'View' })
    )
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

  it('pre-filters by initialChannelId with all-time range, all sync events, expanded advanced filter, and clears URL search on reset', async () => {
    const user = userEvent.setup()
    const onResetSearch = vi.fn()

    renderViewer('all', { initialChannelId: '42', onResetSearch })

    expect(await screen.findByText('mang-alice-305')).toBeTruthy()

    // Initial request filters by channel_id without restricting to today or delta-only
    const initialParams = get.mock.calls[0]?.[1]?.params as Record<
      string,
      unknown
    >
    expect(initialParams).toEqual({
      p: 1,
      page_size: 20,
      channel_id: 42,
    })

    // Advanced filter row is expanded so the active Master channel ID is visible
    expect(screen.getByLabelText('Master channel ID')).toHaveValue('42')
    expect(
      screen.getByRole('switch', { name: 'Usage changed only' })
    ).not.toBeChecked()
    expect(screen.getByRole('button', { name: 'Reset' })).toBeEnabled()

    // Reset restores defaults and notifies route search cleanup
    await user.click(screen.getByRole('button', { name: 'Reset' }))
    expect(onResetSearch).toHaveBeenCalledTimes(1)
    await waitFor(() => {
      const lastParams = get.mock.calls.at(-1)?.[1]?.params as Record<
        string,
        unknown
      >
      expect(lastParams.channel_id).toBeUndefined()
      expect(lastParams.only_delta).toBe(true)
      expect(lastParams.start_timestamp).toEqual(expect.any(Number))
      expect(lastParams.end_timestamp).toEqual(expect.any(Number))
    })
  })
})

describe('ChannelSyncLogsViewer owner scope', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    get.mockResolvedValue({
      data: { success: true, message: '', data: ownerChannelPage },
    })
  })

  afterEach(() => {
    cleanup()
  })

  it('queries the owner endpoint when scope is own', async () => {
    renderViewer('own')

    expect(await screen.findByText('prod-openai-01')).toBeTruthy()
    expect(get).toHaveBeenCalledWith(
      '/api/channel/sync-logs',
      expect.objectContaining({
        params: expect.objectContaining({ p: 1, page_size: 20 }),
      })
    )
    expect(get).not.toHaveBeenCalledWith(
      '/api/dispatcher/channel-sync-logs',
      expect.anything()
    )
  })

  it('shows owners the downstream ban reason in the row and details', async () => {
    const user = userEvent.setup()
    const banReason = '[自动禁用] status code 401: invalid api key'
    get.mockResolvedValueOnce({
      data: {
        success: true,
        message: '',
        data: {
          ...ownerChannelPage,
          items: [
            {
              ...ownerChannelPage.items[0],
              status: 'success',
              event: 'marked_dead',
              remote_status: 3,
              ban_reason: banReason,
              ban_time: 1700000590,
              error_message: '',
            },
          ],
        },
      },
    })
    renderViewer('own')

    expect(await screen.findByText(banReason)).toBeTruthy()
    await user.click(
      within(screen.getByRole('table')).getByRole('button', { name: 'View' })
    )
    expect(
      await screen.findByText('Downstream channel sync details')
    ).toBeTruthy()
    expect(screen.getAllByText(banReason)).toHaveLength(2)
  })

  it('opens owner details without sync batch, raw JSON, or copy action', async () => {
    const user = userEvent.setup()
    renderViewer('own')

    expect(await screen.findByText('prod-openai-01')).toBeTruthy()
    await user.click(screen.getByRole('button', { name: /Expand/ }))
    expect(screen.queryByLabelText('Sync batch ID')).toBe(null)

    await user.click(
      within(screen.getByRole('table')).getByRole('button', { name: 'View' })
    )

    expect(
      await screen.findByText('Downstream channel sync details')
    ).toBeTruthy()
    expect(screen.queryByText(/Sync batch ID/)).toBe(null)
    expect(document.querySelector('pre')).toBe(null)
    expect(screen.queryByRole('button', { name: 'Copy JSON' })).toBe(null)
    expect(
      screen.getAllByText('Failed to fetch downstream channel stats').length
    ).toBeGreaterThan(0)
  })
})

describe('SyncLogs page role gating', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    get.mockImplementation((url: string) => {
      if (url === '/api/dispatcher/sync-logs') {
        return Promise.resolve({
          data: { success: true, message: '', data: sampleRunPage },
        })
      }
      if (url === '/api/channel/sync-logs') {
        return Promise.resolve({
          data: { success: true, message: '', data: ownerChannelPage },
        })
      }
      return Promise.resolve({
        data: { success: true, message: '', data: sampleChannelPage },
      })
    })
  })

  afterEach(() => {
    cleanup()
    useAuthStore.getState().auth.setUser(null)
  })

  function renderPage(props?: SyncLogsProps) {
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    return render(
      <QueryClientProvider client={queryClient}>
        <SyncLogs {...props} />
      </QueryClientProvider>
    )
  }

  it('shows an admin only their own channel log without sync runs or manual sync', async () => {
    useAuthStore.getState().auth.setUser({
      id: 2,
      username: 'supplier',
      role: 10,
    })
    renderPage({ initialChannelId: '42' })

    expect(await screen.findByText('prod-openai-01')).toBeTruthy()
    expect(get).toHaveBeenCalledWith(
      '/api/channel/sync-logs',
      expect.objectContaining({
        params: { p: 1, page_size: 20, channel_id: 42 },
      })
    )
    expect(screen.queryByRole('button', { name: 'Sync usage now' })).toBe(null)
    expect(screen.queryByRole('tab', { name: 'Sync runs' })).toBe(null)
  })

  it('keeps manual sync and sync runs for root', async () => {
    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'root',
      role: 100,
    })
    renderPage()

    expect(await screen.findByText('mang-alice-305')).toBeTruthy()
    expect(get).toHaveBeenCalledWith(
      '/api/dispatcher/channel-sync-logs',
      expect.anything()
    )
    expect(screen.getByRole('button', { name: 'Sync usage now' })).toBeTruthy()
    expect(screen.getByRole('tab', { name: 'Sync runs' })).toBeTruthy()
  })

  it('validates sync logs route search params for valid and invalid channelId', () => {
    expect(syncLogsSearchSchema.parse({ channelId: '42' })).toEqual({
      channelId: 42,
    })
    expect(syncLogsSearchSchema.parse({ channelId: 42 })).toEqual({
      channelId: 42,
    })
    expect(syncLogsSearchSchema.parse({ channelId: '0' })).toEqual({
      channelId: undefined,
    })
    expect(syncLogsSearchSchema.parse({ channelId: '-5' })).toEqual({
      channelId: undefined,
    })
    expect(syncLogsSearchSchema.parse({ channelId: 'abc' })).toEqual({
      channelId: undefined,
    })
    expect(syncLogsSearchSchema.parse({})).toEqual({
      channelId: undefined,
    })
  })
})
