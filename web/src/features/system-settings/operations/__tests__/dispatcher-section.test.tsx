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
  DispatcherConfigPayload,
  DispatcherSyncLogPage,
} from '../dispatcher-api'
import { DispatcherSection } from '../dispatcher-section'

const { get, post, put } = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  put: vi.fn(),
}))

vi.mock('@/lib/api', () => ({ api: { get, post, put } }))
vi.mock('sonner', () => ({ toast: { success: vi.fn(), error: vi.fn() } }))
vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, opts?: Record<string, unknown>) => {
      if (!opts) return key
      return key.replaceAll(/\{\{(\w+)\}\}/g, (_, k) => String(opts[k] ?? ''))
    },
    i18n: { resolvedLanguage: 'en', language: 'en' },
  }),
}))

const samplePayload: DispatcherConfigPayload = {
  config: {
    revision: 'rev-1',
    enabled: true,
    poll_interval_seconds: 5,
    delivery_batch: 200,
    retry_max_attempts: 8,
    retry_base_delay_seconds: 5,
    retry_max_delay_seconds: 1800,
    idempotency_name_check: true,
    usage_sync_enabled: true,
    usage_sync_interval_seconds: 300,
    usage_dead_handling: true,
    usage_dead_group: '已死',
    dispatch_info_enabled: true,
    quota_per_unit: 500000,
    group_sync_enabled: false,
    group_sync_interval_seconds: 86400,
    group_sync_default_ratio: 1,
    group_sync_skip: [],
    azure_sync_enabled: true,
    azure_sync_interval_seconds: 21600,
    openai_sync_enabled: true,
    openai_sync_interval_seconds: 21600,
    azure_default_api_version: '2025-04-01-preview',
    azure_guard_enabled: false,
    azure_guard_keyword: '高等级',
    azure_guard_min_tier: 5,
    dashboard_sync_enabled: true,
    dashboard_sync_interval_seconds: 300,
    routing_mode: 'prefix',
    route_separator: '-',
    route_prefixes: { noahgrape: 'noahgrape' },
    route_direct: {},
    route_type: {},
    routes: [],
    unmatched_policy: 'skip',
    transform_name_prefix: 'mang-',
    downstreams: [
      {
        name: 'noahgrape',
        base_url: 'https://noah.example.com',
        auth_mode: 'token',
        token: '',
        token_configured: true,
        user_id: '55',
        send_user_header: true,
        enabled: true,
        proxy: '',
        statistics_mode: 'data',
      },
    ],
  },
  status: {
    enabled: true,
    running: true,
    counts: { ok: 12, pending: 1 },
    last_tick_at: 1700000000,
    last_usage_sync_at: 1700000000,
    last_man_usage_sync_at: 0,
    last_dashboard_sync_at: 1700000000,
    last_group_sync_at: 0,
    last_azure_probe_at: 0,
    last_openai_probe_at: 0,
    last_error: '',
  },
}

function renderSection() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <DispatcherSection />
    </QueryClientProvider>
  )
}

const sampleSyncLogPage: DispatcherSyncLogPage = {
  page: 1,
  page_size: 10,
  total: 1,
  items: [
    {
      id: 101,
      sync_type: 'usage_sync',
      trigger_source: 'scheduled',
      status: 'partial',
      started_at: 1700000100,
      duration_ms: 420,
      target_count: 5,
      success_count: 4,
      failed_count: 1,
      updated_count: 2,
      node_name: 'master-1',
      summary: 'targets=5 ok=4 failed=1 updated=2',
      error_message: '1 downstream usage fetches failed',
      details: '{"target_count":5,"success_count":4,"failed_count":1}',
    },
  ],
}

describe('DispatcherSection', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    get.mockImplementation((url: string) => {
      if (url === '/api/dispatcher/sync-logs') {
        return Promise.resolve({
          data: { success: true, message: '', data: sampleSyncLogPage },
        })
      }
      return Promise.resolve({
        data: { success: true, message: '', data: samplePayload },
      })
    })
  })

  afterEach(() => {
    cleanup()
  })

  it('loads dispatcher status, tests downstream connection, triggers sync, and saves changes', async () => {
    post.mockImplementation((url: string) => {
      if (url === '/api/dispatcher/downstreams/test') {
        return Promise.resolve({
          data: {
            success: true,
            message: '',
            data: {
              reachable: true,
              latency_ms: 42,
              group_count: 3,
              message: '',
            },
          },
        })
      }
      return Promise.resolve({
        data: { success: true, message: '', data: samplePayload.status },
      })
    })
    put.mockResolvedValue({
      data: {
        success: true,
        message: '',
        data: {
          config: { ...samplePayload.config, revision: 'rev-2' },
        },
      },
    })

    const user = userEvent.setup()
    renderSection()

    expect(await screen.findByText('Worker running')).toBeTruthy()
    expect(screen.getByText('ok: 12')).toBeTruthy()
    expect(screen.getByText('Token configured')).toBeTruthy()

    await user.click(screen.getByRole('button', { name: 'Test connection' }))
    expect(
      await screen.findByText('Connection successful (42 ms, 3 groups)')
    ).toBeTruthy()

    await user.click(screen.getByRole('button', { name: 'Run dispatch tick' }))
    await waitFor(() => {
      expect(post).toHaveBeenCalledWith(
        '/api/dispatcher/trigger',
        { action: 'tick' },
        { timeout: 60000 }
      )
    })

    await user.click(screen.getByRole('button', { name: 'Add downstream' }))
    await user.click(screen.getByRole('button', { name: 'Save Settings' }))
    await waitFor(() => {
      expect(put).toHaveBeenCalledWith(
        '/api/dispatcher/config',
        expect.objectContaining({
          revision: 'rev-1',
          downstreams: expect.arrayContaining([
            expect.objectContaining({ name: 'noahgrape' }),
            expect.objectContaining({ name: '' }),
          ]),
        })
      )
    })
  })

  it('displays persisted sync logs, filters by type/status, and opens details dialog', async () => {
    const user = userEvent.setup()
    renderSection()

    expect(await screen.findByText('Usage sync logs')).toBeTruthy()
    expect(
      await screen.findByText('1 downstream usage fetches failed')
    ).toBeTruthy()
    expect(screen.getByText('targets=5 ok=4 failed=1 updated=2')).toBeTruthy()

    await user.click(screen.getByRole('button', { name: 'View' }))
    expect(await screen.findByText('Sync log details')).toBeTruthy()
    expect(screen.getByText('master-1')).toBeTruthy()

    await user.click(screen.getAllByRole('button', { name: 'Close' })[0])

    await user.selectOptions(
      screen.getByLabelText('Sync type'),
      'dashboard_sync'
    )
    await user.selectOptions(screen.getByLabelText('Status'), 'failed')

    await waitFor(() => {
      expect(get).toHaveBeenCalledWith('/api/dispatcher/sync-logs', {
        params: {
          p: 1,
          page_size: 10,
          sync_type: 'dashboard_sync',
          status: 'failed',
          start_timestamp: expect.any(Number),
          end_timestamp: expect.any(Number),
        },
      })
    })

    await user.selectOptions(screen.getByLabelText('Trigger'), 'manual')
    await user.click(
      screen.getByRole('button', { name: /^\d{4}-\d{2}-\d{2} / })
    )
    await user.click(screen.getByRole('button', { name: '7 Days' }))

    await waitFor(() => {
      expect(get).toHaveBeenCalledWith(
        '/api/dispatcher/sync-logs',
        expect.objectContaining({
          params: expect.objectContaining({
            p: 1,
            page_size: 10,
            sync_type: 'dashboard_sync',
            status: 'failed',
            trigger_source: 'manual',
            start_timestamp: expect.any(Number),
            end_timestamp: expect.any(Number),
          }),
        })
      )
    })

    await user.click(screen.getByRole('button', { name: 'Status guide' }))
    expect(
      await screen.findByText(
        'Some targets succeeded while others failed in this run.'
      )
    ).toBeTruthy()
    await user.keyboard('{Escape}')

    await user.click(screen.getByRole('button', { name: 'Reset' }))
    await waitFor(() => {
      expect(get).toHaveBeenLastCalledWith('/api/dispatcher/sync-logs', {
        params: {
          p: 1,
          page_size: 10,
          start_timestamp: expect.any(Number),
          end_timestamp: expect.any(Number),
        },
      })
    })
  })

  it('edits global per-type model whitelists and downstream overrides (custom and no-filter) before saving', async () => {
    put.mockResolvedValue({
      data: {
        success: true,
        message: '',
        data: {
          config: { ...samplePayload.config, revision: 'rev-2' },
        },
      },
    })

    const user = userEvent.setup()
    renderSection()

    expect(
      await screen.findByText('Push model whitelist (global)')
    ).toBeTruthy()

    const openaiTextarea = screen.getByRole('textbox', { name: /OpenAI/ })
    await user.type(openaiTextarea, 'gpt-5, gpt-4o{enter}gpt-5')

    await user.selectOptions(
      screen.getByLabelText('Add override channel type'),
      '1'
    )
    await user.click(screen.getByRole('button', { name: 'Add override' }))

    await user.selectOptions(
      screen.getByLabelText('Override mode for OpenAI'),
      'disable'
    )

    await user.selectOptions(
      screen.getByLabelText('Add override channel type'),
      '3'
    )
    await user.click(screen.getByRole('button', { name: 'Add override' }))
    await user.type(
      screen.getByLabelText('Model whitelist for Azure'),
      'gpt-5.4'
    )

    await user.click(screen.getByRole('button', { name: 'Save Settings' }))
    await waitFor(() => {
      expect(put).toHaveBeenCalledWith(
        '/api/dispatcher/config',
        expect.objectContaining({
          model_whitelists: {
            '1': ['gpt-5', 'gpt-4o'],
          },
          downstreams: expect.arrayContaining([
            expect.objectContaining({
              name: 'noahgrape',
              model_whitelists: {
                '1': [],
                '3': ['gpt-5.4'],
              },
            }),
          ]),
        })
      )
    })
  })
})
