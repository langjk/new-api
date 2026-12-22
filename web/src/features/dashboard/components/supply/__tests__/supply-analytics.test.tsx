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
import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { SupplyAnalyticsDashboard } from '../supply-analytics-dashboard'

vi.mock('@visactor/react-vchart', () => ({ VChart: () => null }))
vi.mock('@visactor/vchart', () => ({
  ThemeManager: { setCurrentTheme: vi.fn() },
}))

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('SupplyAnalyticsDashboard', () => {
  it('renders supply summary, Azure tier/region breakdown, ban reasons, and reloads on window switch', async () => {
    const getSpy = vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        quota_per_unit: 500000,
        data: {
          scope: 'own',
          days: 14,
          generated_at: 1700000000,
          summary: {
            total: 10,
            enabled: 7,
            auto_disabled: 1,
            manually_disabled: 1,
            staging: 2,
            dead: 1,
            azure_total: 8,
            azure_probed: 6,
            azure_ptu: 2,
            added_in_window: 4,
            died_in_window: 1,
          },
          by_source: [
            {
              source: 'gpt-azure',
              total: 8,
              enabled: 6,
              auto_disabled: 1,
              manually_disabled: 0,
              staging: 2,
              dead: 1,
              used_quota: 1_000_000,
            },
          ],
          today: {
            day_start: 1700000000,
            total: 3,
            enabled: 2,
            auto_disabled: 0,
            manually_disabled: 0,
            staging: 1,
            dead: 0,
            yesterday_total: 1,
            azure_total: 2,
            azure_enabled: 2,
            azure_auto_disabled: 0,
            azure_manually_disabled: 0,
            azure_staging: 0,
            azure_dead: 0,
            azure_probed: 1,
            azure_ptu: 0,
            azure_unprobed: 1,
            azure_yesterday_total: 0,
            by_type: [],
            azure_tiers: [],
            azure_regions: [],
            hourly: [{ hour_start: 1700000000, added: 3, azure_added: 2 }],
          },
          by_type: [
            {
              type: 3,
              total: 8,
              enabled: 6,
              auto_disabled: 1,
              manually_disabled: 0,
              staging: 2,
              dead: 1,
              added_today: 2,
              added_in_window: 4,
              used_quota: 1_000_000,
            },
          ],
          by_creator: [],
          azure_tiers: [
            { tier: 'PTU', total: 2, enabled: 2, dead: 0 },
            { tier: 'T5', total: 4, enabled: 3, dead: 1 },
            { tier: 'unprobed', total: 2, enabled: 1, dead: 0 },
          ],
          azure_regions: [{ region: 'eastus2', total: 6, enabled: 5, dead: 1 }],
          ban_reasons: [
            {
              reason: 'upstream 401 invalid key',
              event_count: 3,
              channel_count: 2,
            },
          ],
          lifecycle_trend: [{ day_start: 1699920000, added: 4, dead: 1 }],
        },
      },
    })

    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const router = createRouter({
      routeTree: createRootRoute({ component: SupplyAnalyticsDashboard }),
      history: createMemoryHistory({ initialEntries: ['/'] }),
    })
    const user = userEvent.setup()

    render(
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    )

    expect(await screen.findByText('7 / 10')).toBeInTheDocument()
    expect(screen.getByText('6 / 8')).toBeInTheDocument()
    await user.click(screen.getByRole('tab', { name: 'By source' }))
    expect(await screen.findByText('gpt-azure')).toBeInTheDocument()
    expect(screen.getByText('eastus2')).toBeInTheDocument()
    expect(screen.getByText('upstream 401 invalid key')).toBeInTheDocument()
    expect(
      screen.getByText(
        'Showing channels owned by your account and your sub-accounts'
      )
    ).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: '30 Days' }))
    expect(getSpy).toHaveBeenCalledWith(
      '/api/data/supply-analytics',
      expect.objectContaining({
        params: expect.objectContaining({ days: 30 }),
      })
    )
  })
})
