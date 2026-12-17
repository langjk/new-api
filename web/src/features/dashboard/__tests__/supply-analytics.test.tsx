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
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
} from '@tanstack/react-router'
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import type { HubSupplyAnalyticsData } from '../api'
import { SupplyAnalyticsDashboard } from '../components/supply/supply-analytics-dashboard'

vi.mock('@visactor/react-vchart', () => ({ VChart: () => null }))
vi.mock('@visactor/vchart', () => ({
  ThemeManager: { setCurrentTheme: vi.fn() },
}))

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

function buildSamplePayload(
  overrides?: Partial<HubSupplyAnalyticsData>
): HubSupplyAnalyticsData {
  const dayStart = 1797465600
  const hourly = Array.from({ length: 24 }, (_, idx) => {
    let added = 0
    let azureAdded = 0
    if (idx === 1) {
      added = 3
      azureAdded = 2
    } else if (idx === 2) {
      added = 2
      azureAdded = 1
    }
    return {
      hour_start: dayStart + idx * 3600,
      added,
      azure_added: azureAdded,
    }
  })

  return {
    scope: 'all',
    days: 14,
    generated_at: dayStart + 12 * 3600,
    today_start: dayStart,
    summary: {
      total: 12,
      enabled: 8,
      auto_disabled: 2,
      manually_disabled: 1,
      staging: 2,
      dead: 1,
      azure_total: 7,
      azure_probed: 6,
      azure_ptu: 2,
      added_in_window: 9,
      died_in_window: 1,
      added_today: 5,
      added_yesterday: 2,
      azure_added_today: 3,
      azure_added_yesterday: 1,
      azure_added_in_window: 5,
    },
    today: {
      day_start: dayStart,
      total: 5,
      enabled: 3,
      auto_disabled: 1,
      manually_disabled: 1,
      staging: 1,
      dead: 0,
      yesterday_total: 2,
      azure_total: 3,
      azure_enabled: 2,
      azure_auto_disabled: 1,
      azure_manually_disabled: 0,
      azure_staging: 1,
      azure_dead: 0,
      azure_probed: 2,
      azure_ptu: 1,
      azure_unprobed: 1,
      azure_yesterday_total: 1,
      by_type: [
        {
          type: 3,
          total: 3,
          enabled: 2,
          auto_disabled: 1,
          manually_disabled: 0,
          staging: 1,
          dead: 0,
          added_today: 3,
          added_in_window: 3,
          used_quota: 0,
        },
        {
          type: 1,
          total: 1,
          enabled: 1,
          auto_disabled: 0,
          manually_disabled: 0,
          staging: 0,
          dead: 0,
          added_today: 1,
          added_in_window: 1,
          used_quota: 0,
        },
        {
          type: 14,
          total: 1,
          enabled: 0,
          auto_disabled: 0,
          manually_disabled: 1,
          staging: 0,
          dead: 0,
          added_today: 1,
          added_in_window: 1,
          used_quota: 0,
        },
      ],
      azure_tiers: [
        {
          tier: 'PTU',
          total: 1,
          enabled: 1,
          auto_disabled: 0,
          manually_disabled: 0,
          staging: 1,
          dead: 0,
          added_today: 1,
          added_in_window: 1,
        },
        {
          tier: 'T5',
          total: 1,
          enabled: 1,
          auto_disabled: 0,
          manually_disabled: 0,
          staging: 0,
          dead: 0,
          added_today: 1,
          added_in_window: 1,
        },
        {
          tier: 'unprobed',
          total: 1,
          enabled: 0,
          auto_disabled: 1,
          manually_disabled: 0,
          staging: 0,
          dead: 0,
          added_today: 1,
          added_in_window: 1,
        },
      ],
      azure_regions: [
        {
          region: 'eastus2',
          total: 2,
          enabled: 2,
          dead: 0,
          added_today: 2,
          added_in_window: 2,
        },
      ],
      hourly,
    },
    by_type: [
      {
        type: 3,
        total: 7,
        enabled: 5,
        auto_disabled: 1,
        manually_disabled: 0,
        staging: 2,
        dead: 1,
        added_today: 3,
        added_in_window: 5,
        used_quota: 500000,
      },
      {
        type: 1,
        total: 4,
        enabled: 3,
        auto_disabled: 1,
        manually_disabled: 0,
        staging: 0,
        dead: 0,
        added_today: 1,
        added_in_window: 3,
        used_quota: 250000,
      },
      {
        type: 24,
        total: 1,
        enabled: 0,
        auto_disabled: 0,
        manually_disabled: 1,
        staging: 0,
        dead: 0,
        added_today: 0,
        added_in_window: 1,
        used_quota: 0,
      },
    ],
    by_source: [
      {
        source: 'gpt-azure',
        total: 7,
        enabled: 5,
        auto_disabled: 1,
        manually_disabled: 0,
        staging: 2,
        dead: 1,
        added_today: 3,
        added_in_window: 5,
        used_quota: 500000,
      },
      {
        source: 'claude-azure',
        total: 1,
        enabled: 0,
        auto_disabled: 0,
        manually_disabled: 1,
        staging: 0,
        dead: 0,
        added_today: 1,
        added_in_window: 1,
        used_quota: 0,
      },
    ],
    azure_tiers: [
      {
        tier: 'PTU',
        total: 2,
        enabled: 2,
        auto_disabled: 0,
        manually_disabled: 0,
        staging: 1,
        dead: 0,
        added_today: 1,
        added_in_window: 2,
      },
      {
        tier: 'T5',
        total: 4,
        enabled: 3,
        auto_disabled: 0,
        manually_disabled: 0,
        staging: 1,
        dead: 1,
        added_today: 1,
        added_in_window: 2,
      },
      {
        tier: 'unprobed',
        total: 1,
        enabled: 0,
        auto_disabled: 1,
        manually_disabled: 0,
        staging: 0,
        dead: 0,
        added_today: 1,
        added_in_window: 1,
      },
    ],
    azure_regions: [
      {
        region: 'eastus2',
        total: 5,
        enabled: 4,
        dead: 1,
        added_today: 2,
        added_in_window: 4,
      },
    ],
    by_creator: [
      {
        owner_id: 10,
        username: 'sup-alpha',
        total: 8,
        enabled: 6,
        auto_disabled: 1,
        manually_disabled: 1,
        staging: 1,
        dead: 0,
        added_today: 3,
        added_in_window: 5,
        azure_total: 5,
        azure_added_today: 2,
        azure_tiers_today: [
          { tier: 'PTU', count: 1 },
          { tier: 'T5', count: 1 },
        ],
      },
    ],
    ban_reasons: [],
    lifecycle_trend: [
      { day_start: dayStart, added: 5, azure_added: 3, dead: 0 },
    ],
    ...overrides,
  }
}

async function renderSupplyDashboard(payload: HubSupplyAnalyticsData) {
  const getSpy = vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      quota_per_unit: 500000,
      data: payload,
    },
  })

  const rootRoute = createRootRoute({ component: Outlet })
  const supplyRoute = createRoute({
    getParentRoute: () => rootRoute,
    path: '/dashboard/supply',
    component: SupplyAnalyticsDashboard,
  })
  const channelsRoute = createRoute({
    getParentRoute: () => rootRoute,
    path: '/channels',
    component: () => <div>Channels</div>,
  })
  const router = createRouter({
    routeTree: rootRoute.addChildren([supplyRoute, channelsRoute]),
    history: createMemoryHistory({ initialEntries: ['/dashboard/supply'] }),
  })
  await router.load()

  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )

  return { getSpy }
}

describe('SupplyAnalyticsDashboard', () => {
  it('displays today additions, channel types, Azure tiers, and supplier breakdown', async () => {
    const { getSpy } = await renderSupplyDashboard(buildSamplePayload())

    const todayRegion = await screen.findByRole('region', {
      name: "Today's new channels overview",
    })
    expect(within(todayRegion).getByText('+5')).toBeInTheDocument()
    expect(within(todayRegion).getAllByText('+3').length).toBeGreaterThanOrEqual(
      1
    )
    expect(within(todayRegion).getByText('PTU × 1')).toBeInTheDocument()
    expect(screen.getByText('T5 × 1')).toBeInTheDocument()
    expect(screen.getByText('sup-alpha')).toBeInTheDocument()
    expect(screen.getByText('eastus2')).toBeInTheDocument()

    expect(getSpy).toHaveBeenCalledWith(
      '/api/data/supply-analytics',
      expect.objectContaining({
        params: expect.objectContaining({
          days: 14,
          tz_offset: expect.any(Number),
        }),
      })
    )
  })

  it('filters inventory table to added today only and switches between type and source views', async () => {
    await renderSupplyDashboard(buildSamplePayload())

    const inventoryTable = await screen.findByRole('table', {
      name: 'Fine-grained channel inventory',
    })
    expect(within(inventoryTable).getAllByRole('row')).toHaveLength(4) // header + 3 types

    fireEvent.click(screen.getByRole('button', { name: 'Added today only' }))
    expect(within(inventoryTable).getAllByRole('row')).toHaveLength(3) // header + 2 types added today

    fireEvent.click(screen.getByRole('tab', { name: 'By source' }))
    const sourceTable = await screen.findByRole('table', {
      name: 'Inventory by channel source',
    })
    expect(within(sourceTable).getByText('gpt-azure')).toBeInTheDocument()
    expect(within(sourceTable).getByText('claude-azure')).toBeInTheDocument()
  })

  it('shows empty states when no channels were added today', async () => {
    const base = buildSamplePayload()
    await renderSupplyDashboard(
      buildSamplePayload({
        today: {
          ...base.today,
          total: 0,
          enabled: 0,
          staging: 0,
          auto_disabled: 0,
          manually_disabled: 0,
          azure_total: 0,
          azure_enabled: 0,
          azure_probed: 0,
          azure_ptu: 0,
          azure_unprobed: 0,
          by_type: [],
          azure_tiers: [],
          azure_regions: [],
          hourly: base.today.hourly.map((point) => ({
            ...point,
            added: 0,
            azure_added: 0,
          })),
        },
      })
    )

    expect(await screen.findByText("Today's new channels")).toBeInTheDocument()
    expect(screen.getAllByText('No channels added today').length).toBeGreaterThanOrEqual(1)
    expect(
      screen.getAllByText('No Azure channels added today').length
    ).toBeGreaterThanOrEqual(1)
  })
})
