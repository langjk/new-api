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
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import type { AccountSettlementListData } from '../api'
import { SettlementRecordsDashboard } from '../components/settlements/settlement-records-dashboard'

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  useAuthStore.setState(useAuthStore.getInitialState(), true)
  window.localStorage.clear()
})

function buildSettlementListFixture(
  overrides: Partial<AccountSettlementListData> = {}
): AccountSettlementListData {
  return {
    items: [
      {
        id: 11,
        user_id: 2,
        username: 'alice',
        display_name: 'Alice Primary',
        quota: 50_000_000,
        settled_at: 1734500000,
        remark: 'December batch 1',
        status: 'active',
        operator_id: 1,
        operator_username: 'root',
        voided_at: 0,
        voided_by: 0,
        voided_by_username: '',
        void_reason: '',
        created_at: 1734500100,
        updated_at: 1734500100,
      },
      {
        id: 12,
        user_id: 3,
        username: 'alice_sub',
        display_name: 'Alice Sub',
        parent_id: 2,
        parent_username: 'alice',
        quota: 10_000_000,
        settled_at: 1734400000,
        remark: 'Duplicate entry',
        status: 'voided',
        operator_id: 1,
        operator_username: 'root',
        voided_at: 1734450000,
        voided_by: 1,
        voided_by_username: 'root',
        void_reason: 'Entered twice',
        created_at: 1734400100,
        updated_at: 1734450000,
      },
    ],
    total: 2,
    page: 1,
    page_size: 20,
    can_manage: true,
    summary: {
      total_consumed_quota: 150_000_000,
      total_settled_quota: 50_000_000,
      total_unsettled_quota: 100_000_000,
      filtered_active_quota: 50_000_000,
      filtered_active_count: 1,
      filtered_voided_count: 1,
    },
    accounts: [
      {
        user_id: 2,
        username: 'alice',
        display_name: 'Alice Primary',
        consumed_quota: 100_000_000,
        settled_quota: 50_000_000,
        unsettled_quota: 50_000_000,
        settlement_count: 1,
        last_settled_at: 1734500000,
      },
      {
        user_id: 3,
        username: 'alice_sub',
        display_name: 'Alice Sub',
        parent_id: 2,
        parent_username: 'alice',
        consumed_quota: 50_000_000,
        settled_quota: 0,
        unsettled_quota: 50_000_000,
        settlement_count: 0,
      },
    ],
    ...overrides,
  }
}

function renderSettlements(initialUserId?: number) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={client}>
      <SettlementRecordsDashboard initialUserId={initialUserId} />
    </QueryClientProvider>
  )
}

describe('SettlementRecordsDashboard', () => {
  it('renders reconciliation summary, records, and allows root to create and void settlements', async () => {
    vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        quota_per_unit: 500000,
        data: buildSettlementListFixture({ can_manage: true }),
      },
    })
    const postSpy = vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: true,
        quota_per_unit: 500000,
        data: buildSettlementListFixture().items[0],
      },
    })

    renderSettlements()

    expect(await screen.findByText('Alice Primary')).toBeInTheDocument()
    expect(screen.getByText('December batch 1')).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Record settlement' })
    ).toBeInTheDocument()
    // Active row shows Edit & Void; voided row does not duplicate action buttons.
    expect(screen.getAllByRole('button', { name: 'Edit' })).toHaveLength(1)
    expect(screen.getAllByRole('button', { name: 'Void' })).toHaveLength(1)

    // Create settlement via dialog.
    fireEvent.click(screen.getByRole('button', { name: 'Record settlement' }))
    const amountInput = await screen.findByLabelText('Settlement amount (USD)')
    fireEvent.change(amountInput, { target: { value: '25.5' } })
    fireEvent.change(screen.getByLabelText(/Remark/), {
      target: { value: 'Manual payout' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Confirm settlement' }))

    await waitFor(() => {
      expect(postSpy).toHaveBeenCalledWith(
        '/api/data/settlements',
        expect.objectContaining({
          user_id: 2,
          amount_usd: 25.5,
          remark: 'Manual payout',
        })
      )
    })

    // Void active settlement via ConfirmDialog.
    fireEvent.click(screen.getByRole('button', { name: 'Void' }))
    const reasonInput = await screen.findByLabelText(/Void reason/)
    fireEvent.change(reasonInput, { target: { value: 'Wrong amount' } })
    fireEvent.click(screen.getByRole('button', { name: 'Confirm void' }))

    await waitFor(() => {
      expect(postSpy).toHaveBeenCalledWith('/api/data/settlements/11/void', {
        reason: 'Wrong amount',
      })
    })
  })

  it('hides management actions for non-root suppliers while showing sub-account relation', async () => {
    vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        quota_per_unit: 500000,
        data: buildSettlementListFixture({ can_manage: false }),
      },
    })

    renderSettlements()

    expect(await screen.findByText('Alice Sub')).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Record settlement' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Edit' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Void' })
    ).not.toBeInTheDocument()
  })

  it('renders empty state when there are no settlement records', async () => {
    vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        quota_per_unit: 500000,
        data: buildSettlementListFixture({
          items: [],
          total: 0,
          can_manage: false,
        }),
      },
    })

    renderSettlements()

    expect(
      await screen.findByText('No settlement records yet')
    ).toBeInTheDocument()
  })

  it('renders error state when loading settlements fails', async () => {
    vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: false,
        message: 'Backend error',
      },
    })

    renderSettlements()

    expect(
      await screen.findByText('Failed to load settlement records')
    ).toBeInTheDocument()
  })
})
