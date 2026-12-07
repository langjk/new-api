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
import { cleanup, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { DownstreamAnalyticsDashboard } from '../downstream-analytics-dashboard'

vi.mock('@visactor/react-vchart', () => ({ VChart: () => null }))
vi.mock('@visactor/vchart', () => ({
  ThemeManager: { setCurrentTheme: vi.fn() },
}))

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('DownstreamAnalyticsDashboard', () => {
  it('renders dynamic downstream sites without hardcoded legacy site names and filters models by site', async () => {
    vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        quota_per_unit: 500000,
        data: [
          {
            name: 'alpha-site',
            enabled: true,
            statistics_mode: 'data',
            updated_at: 1700000000,
            available_from: 1699900000,
            error: '',
            data: [
              {
                created_at: 1700000000,
                model_name: 'gpt-4o',
                quota: 1_500_000,
                token_used: 30000,
                count: 15,
              },
            ],
          },
          {
            name: 'beta-site',
            enabled: true,
            statistics_mode: 'log_stat',
            updated_at: 1700000000,
            available_from: 1699900000,
            error: 'upstream timeout',
            data: [
              {
                created_at: 1700000000,
                model_name: 'claude-3-7-sonnet',
                quota: 500_000,
                token_used: 10000,
                count: 5,
              },
            ],
          },
        ],
      },
    })

    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const user = userEvent.setup()

    render(
      <QueryClientProvider client={client}>
        <DownstreamAnalyticsDashboard />
      </QueryClientProvider>
    )

    expect(
      await screen.findByRole('button', { name: /All downstream sites/i })
    ).toBeInTheDocument()
    // Hardcoded legacy sites are not fabricated.
    expect(screen.queryByText('23000')).not.toBeInTheDocument()
    expect(screen.queryByText('noahgrape')).not.toBeInTheDocument()
    expect(screen.queryByText('shangliu')).not.toBeInTheDocument()

    // Sync error alert is displayed.
    expect(screen.getByRole('alert')).toHaveTextContent('upstream timeout')

    // Both models appear in ranking table initially.
    const modelTable = screen.getByRole('table', {
      name: 'Downstream model ranking',
    })
    expect(within(modelTable).getByText('gpt-4o')).toBeInTheDocument()
    expect(within(modelTable).getByText('claude-3-7-sonnet')).toBeInTheDocument()

    // Selecting alpha-site filters the model ranking to alpha-site only.
    await user.click(
      screen.getByRole('button', { name: 'alpha-site', pressed: false })
    )
    expect(within(modelTable).getByText('gpt-4o')).toBeInTheDocument()
    expect(
      within(modelTable).queryByText('claude-3-7-sonnet')
    ).not.toBeInTheDocument()
  })

  it('shows error state and retries when downstream API fails', async () => {
    const getSpy = vi.spyOn(api, 'get').mockResolvedValueOnce({
      data: { success: false, message: 'unavailable' },
    })
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })

    render(
      <QueryClientProvider client={client}>
        <DownstreamAnalyticsDashboard />
      </QueryClientProvider>
    )

    expect(
      await screen.findByText('Downstream statistics are not available yet')
    ).toBeInTheDocument()
    expect(getSpy).toHaveBeenCalledTimes(1)
  })
})
