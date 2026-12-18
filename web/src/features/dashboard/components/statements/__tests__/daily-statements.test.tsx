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
import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import type { DailyStatementsData } from '../../../api'
import { DailyStatementsDashboard } from '../daily-statements-dashboard'

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

test('renders monthly calendar, selects day detail, and filters by account', async () => {
  const payload: DailyStatementsData = {
    month: '2026-12',
    timezone: 'Asia/Shanghai',
    settlement_time: '00:05',
    today: '2026-12-18',
    all_users: true,
    selected_user_id: 0,
    available_from: '2026-12-01',
    users: [
      {
        user_id: 56,
        parent_id: 39,
        parent_username: 'pdx',
        username: 'alanHidden',
        display_name: 'alanHidden',
        month_quota: 39587293,
      },
    ],
    summary: {
      month_quota: 45000000,
      settled_quota: 40000000,
      live_quota: 5000000,
      settled_days: 1,
      active_days: 2,
      average_daily_quota: 22500000,
      peak_date: '2026-12-17',
      peak_quota: 40000000,
    },
    days: [
      {
        date: '2026-12-17',
        day_start: 1797436800,
        day_end: 1797523199,
        status: 'settled',
        settled_at: 1797523500,
        quota: 40000000,
        users: [
          {
            user_id: 56,
            parent_id: 39,
            parent_username: 'pdx',
            username: 'alanHidden',
            display_name: 'alanHidden',
            quota: 40000000,
            sources: [{ source: 'gemini-google-vertex', quota: 40000000 }],
            downstreams: [{ downstream: 'noahgrape', quota: 40000000 }],
          },
        ],
        sources: [{ source: 'gemini-google-vertex', quota: 40000000 }],
        downstreams: [{ downstream: 'noahgrape', quota: 40000000 }],
      },
      {
        date: '2026-12-18',
        day_start: 1797523200,
        day_end: 1797609599,
        status: 'live',
        settled_at: 0,
        quota: 5000000,
        users: [],
        sources: [{ source: 'gpt-openai', quota: 5000000 }],
        downstreams: [{ downstream: 'shangliu', quota: 5000000 }],
      },
    ],
  }

  const getSpy = vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      quota_per_unit: 500000,
      data: payload,
    },
  })

  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <DailyStatementsDashboard />
    </QueryClientProvider>
  )

  expect(await screen.findByText('Daily consumption calendar')).toBeTruthy()
  expect(screen.getByText('alanHidden')).toBeTruthy()
  expect(screen.getByText('noahgrape')).toBeTruthy()

  // Switch selected day to 2026-12-18 (live today).
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: /2026-12-18/ }))
  expect(await screen.findByText('gpt-openai')).toBeTruthy()
  expect(screen.getByText('shangliu')).toBeTruthy()

  // Filter by account ID 56 triggers API call with user_id=56.
  await user.selectOptions(screen.getByLabelText('Filter by account'), '56')
  await waitFor(() => {
    expect(getSpy).toHaveBeenCalledWith(
      '/api/data/daily-statements',
      expect.objectContaining({
        params: expect.objectContaining({ user_id: 56 }),
      })
    )
  })
})
