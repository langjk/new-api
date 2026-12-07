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
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import type { HubOverviewData } from '@/features/dashboard/api'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { OverviewDashboard } from '../overview-dashboard'

let client: QueryClient

const ROOT_OVERVIEW_FIXTURE: HubOverviewData = {
  scope: 'all',
  quota_per_unit: 500000,
  channels: {
    total: 12,
    enabled: 8,
    auto_disabled: 2,
    manually_disabled: 1,
    staging: 3,
    dead: 1,
    azure_total: 10,
    azure_probed: 7,
  },
  consumption: {
    available: true,
    total_quota: 5000000,
    recent_quota: 250000,
    recent_available: true,
    recent_status: '',
    updated_at: 1700000000,
    window_start: 1699999700,
    window_end: 1700000000,
    source_count: 3,
    supplier_count: 4,
    error: '',
  },
  channel_alerts: [
    {
      id: 42,
      name: 'azure-east-bad',
      type: 3,
      status: 3,
      group: 'prod-east',
      test_time: 1700000000,
      created_time: 1699990000,
      creator_username: 'supplier-a',
    },
  ],
  dispatcher: {
    enabled: true,
    running: true,
    counts: { ok: 15, failed: 1, pending: 2 },
    last_tick_at: 1700000000,
    last_usage_sync_at: 1699999900,
    last_man_usage_sync_at: 1699999800,
    last_dashboard_sync_at: 1699999700,
    last_group_sync_at: 1699999600,
    last_azure_probe_at: 1699999500,
    last_error: '',
    downstream_total: 2,
    downstream_enabled: 2,
  },
  downstreams: [
    {
      name: 'noahgrape',
      enabled: true,
      statistics_mode: 'data',
      updated_at: 1700000000,
      error: '',
      quota_24h: 1000000,
      requests_24h: 320,
    },
  ],
  incidents: {
    audit_critical_24h: 1,
    audit_high_24h: 2,
    push_failed_24h: 1,
    push_retry_24h: 0,
    push_success_24h: 20,
    sync_failed_24h: 0,
    sync_partial_24h: 1,
    recent_audit_alerts: [
      {
        event_id: 'evt-1',
        created_at: 1700000000,
        severity: 'critical',
        category: 'security',
        action: 'authz.denied',
        username: 'supplier-b',
        route: '/api/channel/99',
        status: 403,
        success: false,
      },
    ],
    recent_push_failures: [
      {
        id: 7,
        pushed_at: 1700000000,
        channel_id: 42,
        channel_name: 'azure-east-bad',
        downstream: 'noahgrape',
        downstream_group: 'prod',
        action: 'create',
        status: 'failed',
        event: 'exhausted',
        error_message: 'HTTP 502 bad gateway',
      },
    ],
    recent_sync_issues: [
      {
        id: 9,
        started_at: 1699999500,
        sync_type: 'usage_sync',
        status: 'partial',
        target_count: 10,
        failed_count: 1,
        summary: '1 downstream failed',
        error_message: 'timeout',
      },
    ],
  },
}

const SUPPLIER_OVERVIEW_FIXTURE: HubOverviewData = {
  scope: 'own',
  quota_per_unit: 500000,
  channels: {
    total: 5,
    enabled: 3,
    auto_disabled: 1,
    manually_disabled: 0,
    staging: 2,
    dead: 1,
    azure_total: 5,
    azure_probed: 4,
  },
  consumption: {
    available: true,
    total_quota: 1500000,
    recent_quota: 50000,
    recent_available: true,
    recent_status: '',
    updated_at: 1700000000,
    window_start: 1699999700,
    window_end: 1700000000,
    source_count: 2,
    error: '',
  },
  channel_alerts: [
    {
      id: 18,
      name: 'my-broken-azure',
      type: 3,
      status: 3,
      group: 'prod-east',
      test_time: 1700000000,
      created_time: 1699990000,
    },
  ],
}

beforeEach(() => {
  window.localStorage.clear()
  useSystemConfigStore.setState(useSystemConfigStore.getInitialState(), true)
  client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
})

afterEach(() => {
  cleanup()
  client.clear()
  vi.restoreAllMocks()
  useAuthStore.setState(useAuthStore.getInitialState(), true)
  useSystemConfigStore.setState(useSystemConfigStore.getInitialState(), true)
  window.localStorage.clear()
})

async function renderOverview() {
  const router = createRouter({
    routeTree: createRootRoute({ component: OverviewDashboard }),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  await router.load()
  return render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
}

describe('hub overview dashboard', () => {
  it('renders root operations overview with dispatcher health and tabbed incidents without local performance panel', async () => {
    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'root',
      role: ROLE.SUPER_ADMIN,
    })

    const getSpy = vi.spyOn(api, 'get').mockImplementation(async (url) => {
      if (url === '/api/data/overview') {
        return { data: { success: true, data: ROOT_OVERVIEW_FIXTURE } }
      }
      if (url === '/api/status') {
        return {
          data: {
            data: {
              announcements_enabled: false,
              faq_enabled: false,
            },
          },
        }
      }
      throw new Error(`Unexpected request: ${url}`)
    })

    const user = userEvent.setup()
    await renderOverview()

    expect(await screen.findByText('8 / 12')).toBeInTheDocument()
    expect(screen.getByText('noahgrape')).toBeInTheDocument()
    expect(screen.getByText('azure-east-bad')).toBeInTheDocument()
    expect(screen.getByText('Quick operations')).toBeInTheDocument()
    expect(screen.queryByText('Performance health')).not.toBeInTheDocument()
    expect(getSpy).not.toHaveBeenCalledWith(
      '/api/data/perf-metrics/summary',
      expect.anything()
    )
    expect(screen.queryByText('Supply workflow')).not.toBeInTheDocument()

    await user.click(screen.getByRole('tab', { name: /Security/i }))
    expect(await screen.findByText('authz.denied')).toBeInTheDocument()
    expect(screen.getByText('supplier-b')).toBeInTheDocument()

    await user.click(screen.getByRole('tab', { name: /Dispatch/i }))
    expect(await screen.findByText('HTTP 502 bad gateway')).toBeInTheDocument()
    expect(screen.getByText('usage_sync')).toBeInTheDocument()
  })

  it('renders supplier workbench with own channels, workflow steps, and staging notice without root panels', async () => {
    useAuthStore.getState().auth.setUser({
      id: 2,
      username: 'alice',
      role: ROLE.ADMIN,
    })

    vi.spyOn(api, 'get').mockImplementation(async (url) => {
      if (url === '/api/data/overview') {
        return { data: { success: true, data: SUPPLIER_OVERVIEW_FIXTURE } }
      }
      if (url === '/api/status') {
        return {
          data: {
            data: {
              announcements_enabled: false,
              faq_enabled: false,
            },
          },
        }
      }
      throw new Error(`Unexpected request: ${url}`)
    })

    await renderOverview()

    expect(await screen.findByText('3 / 5')).toBeInTheDocument()
    expect(screen.getByText('Supply workflow')).toBeInTheDocument()
    expect(screen.getByText('my-broken-azure')).toBeInTheDocument()
    expect(
      screen.getByText(/default staging group awaiting group assignment/i)
    ).toBeInTheDocument()
    expect(
      screen.queryByText('Dispatch & downstream health')
    ).not.toBeInTheDocument()
    expect(screen.queryByText('Quick operations')).not.toBeInTheDocument()
    expect(screen.queryByText('Performance health')).not.toBeInTheDocument()
  })

  it('renders minimal fallback for common users without calling admin overview APIs', async () => {
    useAuthStore.getState().auth.setUser({
      id: 3,
      username: 'regular',
      role: ROLE.USER,
    })

    const getSpy = vi.spyOn(api, 'get').mockImplementation(async (url) => {
      if (url === '/api/status') {
        return {
          data: {
            data: {
              announcements_enabled: false,
              faq_enabled: false,
            },
          },
        }
      }
      throw new Error(`Unexpected request: ${url}`)
    })

    await renderOverview()

    expect(await screen.findByText('Account overview')).toBeInTheDocument()
    expect(getSpy).not.toHaveBeenCalledWith(
      '/api/data/overview',
      expect.anything()
    )
    expect(getSpy).not.toHaveBeenCalledWith(
      '/api/data/perf-metrics/summary',
      expect.anything()
    )
  })

  it('shows error state and retries when overview fetch fails', async () => {
    useAuthStore.getState().auth.setUser({
      id: 2,
      username: 'alice',
      role: ROLE.ADMIN,
    })

    let attempts = 0
    vi.spyOn(api, 'get').mockImplementation(async (url) => {
      if (url === '/api/data/overview') {
        attempts += 1
        if (attempts === 1) {
          return { data: { success: false, message: 'temporary failure' } }
        }
        return { data: { success: true, data: SUPPLIER_OVERVIEW_FIXTURE } }
      }
      if (url === '/api/status') {
        return {
          data: {
            data: {
              announcements_enabled: false,
              faq_enabled: false,
            },
          },
        }
      }
      throw new Error(`Unexpected request: ${url}`)
    })

    const user = userEvent.setup()
    await renderOverview()

    expect(
      await screen.findByText('Failed to load overview data')
    ).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: /Try again|Retry/i }))

    await waitFor(() => {
      expect(screen.getByText('3 / 5')).toBeInTheDocument()
    })
  })
})
