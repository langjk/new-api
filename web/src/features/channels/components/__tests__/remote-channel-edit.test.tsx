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
import { act, render as renderUI, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { DispatchInfoCell } from '../dispatch-info-cell'

const multiTargetRaw = JSON.stringify([
  {
    ds: 'noahgrape',
    g: 'azure',
    rid: 123,
    st: 'ok',
    usd: 1.5,
    name: 'mang-noah-123',
  },
  {
    ds: 'shangliu',
    g: 'openai',
    rid: 456,
    st: 'dead',
    name: 'mang-shangliu-456',
    old: 1,
    rsn: '[自动禁用] quota exceeded',
  },
])

let queryClient: QueryClient
const render = (ui: ReactNode) =>
  renderUI(<QueryClientProvider client={queryClient}>{ui}</QueryClientProvider>)

beforeEach(() => {
  queryClient = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  })
  useAuthStore.getState().auth.reset()
})

afterEach(() => {
  queryClient.clear()
  vi.restoreAllMocks()
  useAuthStore.getState().auth.reset()
})

test('non-root admin cannot see customer site edit buttons or open the dialog', async () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 2, username: 'supplier', role: ROLE.ADMIN })
  const get = vi.spyOn(api, 'get')
  const user = userEvent.setup()

  render(
    <DispatchInfoCell
      channelId={42}
      channelName='master-az'
      raw={multiTargetRaw}
    />
  )

  expect(
    screen.queryByRole('button', { name: 'Edit Customer Site Channel' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Restore Enabled Status' })
  ).not.toBeInTheDocument()
  await user.click(screen.getByText('noahgrape/azure #123:ok $1.5'))
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  expect(get).not.toHaveBeenCalled()
})

test('root opens customer site channel editor, saves only changed basic fields, and targets customer site', async () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })

  const get = vi.spyOn(api, 'get').mockResolvedValueOnce({
    data: {
      success: true,
      data: {
        channel_id: 42,
        downstream: 'noahgrape',
        remote_channel_id: 123,
        name: 'mang-noah-123',
        type: 3,
        status: 1,
        group: 'azure',
        priority: 10,
        weight: 5,
        auto_ban: 1,
      },
    },
  })
  const put = vi.spyOn(api, 'put').mockResolvedValueOnce({
    data: {
      success: true,
      data: {
        channel_id: 42,
        downstream: 'noahgrape',
        remote_channel_id: 123,
        name: 'mang-noah-updated',
        type: 3,
        status: 2,
        group: 'azure',
        priority: 25,
        weight: 8,
        auto_ban: 0,
      },
    },
  })

  const user = userEvent.setup()
  render(
    <DispatchInfoCell
      channelId={42}
      channelName='master-az'
      raw={multiTargetRaw}
    />
  )

  await user.click(
    screen.getAllByRole('button', { name: 'Edit Customer Site Channel' })[0]
  )

  const dialog = await screen.findByRole('dialog')
  expect(get).toHaveBeenCalledWith(
    '/api/channel/42/dispatch-channels/noahgrape/123',
    expect.any(Object)
  )

  const nameInput = await within(dialog).findByLabelText('Channel Name')
  expect(nameInput).toHaveValue('mang-noah-123')
  const saveButton = within(dialog).getByRole('button', {
    name: 'Save to Customer Site',
  })
  expect(saveButton).toBeDisabled()

  await user.clear(nameInput)
  await user.type(nameInput, 'mang-noah-updated')
  await user.click(within(dialog).getByRole('radio', { name: 'Disabled' }))

  const priorityInput = within(dialog).getByLabelText('Priority')
  await user.clear(priorityInput)
  await user.type(priorityInput, '25')

  const weightInput = within(dialog).getByLabelText('Weight')
  await user.clear(weightInput)
  await user.type(weightInput, '8')

  await user.click(within(dialog).getByRole('switch', { name: 'Auto Disable' }))

  expect(saveButton).toBeEnabled()
  await user.click(saveButton)

  expect(put).toHaveBeenCalledOnce()
  expect(put).toHaveBeenCalledWith(
    '/api/channel/42/dispatch-channels/noahgrape/123',
    {
      name: 'mang-noah-updated',
      status: 2,
      priority: 25,
      weight: 8,
      auto_ban: 0,
    },
    expect.any(Object)
  )
})

test('root switches between multiple customer site targets and keeps auto-disabled status when editing other fields', async () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })

  const get = vi
    .spyOn(api, 'get')
    .mockResolvedValueOnce({
      data: {
        success: true,
        data: {
          channel_id: 42,
          downstream: 'noahgrape',
          remote_channel_id: 123,
          name: 'mang-noah-123',
          type: 3,
          status: 1,
          group: 'azure',
          priority: 10,
          weight: 5,
          auto_ban: 1,
        },
      },
    })
    .mockResolvedValueOnce({
      data: {
        success: true,
        data: {
          channel_id: 42,
          downstream: 'shangliu',
          remote_channel_id: 456,
          name: 'mang-shangliu-456',
          type: 3,
          status: 3,
          group: 'openai',
          priority: 0,
          weight: 1,
          auto_ban: 1,
          ban_reason: '[自动禁用] quota exceeded',
        },
      },
    })
  const put = vi.spyOn(api, 'put').mockResolvedValueOnce({
    data: {
      success: true,
      data: {
        channel_id: 42,
        downstream: 'shangliu',
        remote_channel_id: 456,
        name: 'mang-shangliu-456',
        type: 3,
        status: 3,
        group: 'openai',
        priority: 15,
        weight: 1,
        auto_ban: 1,
      },
    },
  })

  const user = userEvent.setup()
  render(
    <DispatchInfoCell
      channelId={42}
      channelName='master-az'
      raw={multiTargetRaw}
    />
  )

  await user.click(
    screen.getAllByRole('button', { name: 'Edit Customer Site Channel' })[0]
  )
  const dialog = await screen.findByRole('dialog')
  await within(dialog).findByLabelText('Channel Name')

  const tabs = within(dialog).getAllByRole('tab')
  expect(tabs).toHaveLength(2)
  await user.click(tabs[1])

  expect(get).toHaveBeenLastCalledWith(
    '/api/channel/42/dispatch-channels/shangliu/456',
    expect.any(Object)
  )
  const keepAutoDisabled = await within(dialog).findByRole('radio', {
    name: 'Keep Auto-Disabled',
  })
  expect(keepAutoDisabled).toHaveAttribute('aria-checked', 'true')
  expect(dialog).toHaveTextContent('[自动禁用] quota exceeded')

  const priorityInput = within(dialog).getByLabelText('Priority')
  await user.clear(priorityInput)
  await user.type(priorityInput, '15')
  await user.click(
    within(dialog).getByRole('button', { name: 'Save to Customer Site' })
  )

  expect(put).toHaveBeenCalledWith(
    '/api/channel/42/dispatch-channels/shangliu/456',
    { priority: 15 },
    expect.any(Object)
  )
})

test('fetch error renders retry state and downgrading role closes the open editor', async () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })

  vi.spyOn(api, 'get')
    .mockResolvedValueOnce({
      data: { success: false, message: 'Downstream channel not found' },
    })
    .mockResolvedValueOnce({
      data: {
        success: true,
        data: {
          channel_id: 42,
          downstream: 'noahgrape',
          remote_channel_id: 123,
          name: 'mang-noah-123',
          type: 3,
          status: 1,
          group: 'azure',
          priority: 0,
          weight: 0,
          auto_ban: 1,
        },
      },
    })

  const user = userEvent.setup()
  render(<DispatchInfoCell channelId={42} raw={multiTargetRaw} />)

  await user.click(
    screen.getAllByRole('button', { name: 'Edit Customer Site Channel' })[0]
  )
  const dialog = await screen.findByRole('dialog')
  expect(
    await within(dialog).findByText('Failed to load customer site channel')
  ).toBeVisible()

  await user.click(within(dialog).getByRole('button', { name: 'Retry' }))
  expect(await within(dialog).findByLabelText('Channel Name')).toHaveValue(
    'mang-noah-123'
  )

  act(() => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 2, username: 'admin', role: ROLE.ADMIN })
  })
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
})

test('root restores enabled status directly from dead badge button in dispatch cell', async () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })

  const post = vi.spyOn(api, 'post').mockResolvedValueOnce({
    data: {
      success: true,
      data: {
        channel_id: 42,
        downstream: 'shangliu',
        remote_channel_id: 456,
        name: 'mang-shangliu-456',
        type: 3,
        status: 1,
        group: 'openai',
        priority: 0,
        weight: 1,
        auto_ban: 1,
        used_quota: 2500000,
      },
    },
  })

  const user = userEvent.setup()
  render(
    <DispatchInfoCell
      channelId={42}
      channelName='master-az'
      raw={multiTargetRaw}
    />
  )

  const restoreButtons = screen.getAllByRole('button', {
    name: 'Restore Enabled Status',
  })
  expect(restoreButtons).toHaveLength(1)

  await user.click(restoreButtons[0])

  expect(post).toHaveBeenCalledOnce()
  expect(post).toHaveBeenCalledWith(
    '/api/channel/42/dispatch-channels/shangliu/456/restore',
    undefined,
    expect.any(Object)
  )
})

test('dialog offers Restore Enabled Status when local cache is dead but customer site is already enabled', async () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })

  vi.spyOn(api, 'get').mockResolvedValueOnce({
    data: {
      success: true,
      data: {
        channel_id: 42,
        downstream: 'shangliu',
        remote_channel_id: 456,
        name: 'mang-shangliu-456',
        type: 3,
        status: 1,
        group: 'openai',
        priority: 10,
        weight: 5,
        auto_ban: 0,
        used_quota: 4604621365,
      },
    },
  })
  const post = vi.spyOn(api, 'post').mockResolvedValueOnce({
    data: {
      success: true,
      data: {
        channel_id: 42,
        downstream: 'shangliu',
        remote_channel_id: 456,
        name: 'mang-shangliu-456',
        type: 3,
        status: 1,
        group: 'openai',
        priority: 10,
        weight: 5,
        auto_ban: 0,
        used_quota: 4604621365,
      },
    },
  })

  const user = userEvent.setup()
  render(
    <DispatchInfoCell
      channelId={42}
      channelName='master-az'
      raw={multiTargetRaw}
    />
  )

  await user.click(
    screen.getAllByRole('button', { name: 'Edit Customer Site Channel' })[1]
  )
  const dialog = await screen.findByRole('dialog')

  expect(
    await within(dialog).findByText(
      'Customer site is already enabled while local cache is disabled. Restore to sync status and usage.'
    )
  ).toBeVisible()

  const restoreBtn = within(dialog).getByRole('button', {
    name: 'Restore Enabled Status',
  })
  await user.click(restoreBtn)

  expect(post).toHaveBeenCalledOnce()
  expect(post).toHaveBeenCalledWith(
    '/api/channel/42/dispatch-channels/shangliu/456/restore',
    undefined,
    expect.any(Object)
  )
  expect(
    within(dialog).queryByRole('button', { name: 'Restore Enabled Status' })
  ).not.toBeInTheDocument()
})
