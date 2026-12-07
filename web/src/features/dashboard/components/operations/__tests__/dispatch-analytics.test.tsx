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

import { DispatchAnalyticsDashboard } from '../dispatch-analytics-dashboard'

vi.mock('@visactor/react-vchart', () => ({ VChart: () => null }))
vi.mock('@visactor/vchart', () => ({
  ThemeManager: { setCurrentTheme: vi.fn() },
}))

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('DispatchAnalyticsDashboard', () => {
  it('renders mapping counts, push/sync rates, and switches time windows', async () => {
    const getSpy = vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        data: {
          days: 7,
          granularity: 'day',
          generated_at: 1700000000,
          summary: {
            mapping_total: 20,
            mapping_ok: 16,
            mapping_pending: 1,
            mapping_waiting: 1,
            mapping_failed: 1,
            mapping_archived: 1,
            push_total: 40,
            push_success: 36,
            push_retry: 2,
            push_failed: 2,
            push_skipped: 0,
            push_success_rate: 90,
            has_push_rate: true,
            sync_total: 50,
            sync_success: 48,
            sync_partial: 1,
            sync_failed: 1,
            sync_success_rate: 96,
            has_sync_rate: true,
            sync_avg_duration_ms: 1200,
            push_avg_duration_ms: 350,
          },
          mappings_by_downstream: [
            {
              downstream: 'site-a',
              total: 19,
              ok: 16,
              pending: 1,
              waiting: 0,
              failed: 1,
              archived: 1,
            },
            {
              downstream: '-',
              total: 1,
              ok: 0,
              pending: 0,
              waiting: 1,
              failed: 0,
              archived: 0,
            },
          ],
          push_by_downstream: [
            {
              downstream: 'site-a',
              total: 40,
              success: 36,
              retry: 2,
              failed: 2,
              skipped: 0,
              avg_duration_ms: 350,
            },
          ],
          push_by_action: [
            {
              action: 'create',
              total: 40,
              success: 36,
              retry: 2,
              failed: 2,
              skipped: 0,
            },
          ],
          push_trend: [
            { bucket: 1699920000, success: 36, retry: 2, failed: 2 },
          ],
          sync_by_type: [
            {
              sync_type: 'usage_sync',
              total: 50,
              success: 48,
              partial: 1,
              failed: 1,
              avg_duration_ms: 1200,
            },
          ],
          sync_trend: [
            { bucket: 1699920000, success: 48, partial: 1, failed: 1 },
          ],
        },
      },
    })

    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const router = createRouter({
      routeTree: createRootRoute({ component: DispatchAnalyticsDashboard }),
      history: createMemoryHistory({ initialEntries: ['/'] }),
    })
    await router.load()
    const user = userEvent.setup()

    render(
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    )

    expect(await screen.findByText('16 / 20')).toBeInTheDocument()
    expect(screen.getAllByText('90%').length).toBeGreaterThan(0)
    expect(screen.getAllByText('96%').length).toBeGreaterThan(0)
    expect(screen.getByText('Unassigned')).toBeInTheDocument()
    expect(screen.getByText('Create delivery')).toBeInTheDocument()
    expect(screen.getByText('Usage sync')).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: '1 Day' }))
    expect(getSpy).toHaveBeenCalledWith(
      '/api/data/dispatch-analytics',
      expect.objectContaining({ params: { days: 1 } })
    )
  })
})
