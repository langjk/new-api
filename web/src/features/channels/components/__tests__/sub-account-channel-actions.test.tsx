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
import type { Row } from '@tanstack/react-table'
import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { channelSchema, type Channel } from '../../types'
import { ChannelsDialogs } from '../channels-dialogs'
import { ChannelsProvider } from '../channels-provider'
import { DataTableRowActions } from '../data-table-row-actions'

const originalAuth = useAuthStore.getState().auth

function renderWithRouter(ui: ReactNode) {
  const rootRoute = createRootRoute({
    component: () => ui,
  })
  const router = createRouter({
    routeTree: rootRoute,
    history: createMemoryHistory({ initialEntries: ['/channels'] }),
  })
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <TooltipProvider>
          <RouterProvider router={router} />
        </TooltipProvider>
      </ChannelsProvider>
    </QueryClientProvider>
  )
}

function createSubAccountChannel(overrides?: Partial<Channel>): Channel {
  return channelSchema.parse({
    id: 42,
    name: 'Sub-account OpenAI',
    type: 1,
    key: '',
    status: 1,
    created_time: 1,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 0,
    models: 'gpt-4o,gpt-4o-mini',
    creator_id: 9,
    creator_username: 'sub_vendor',
    creator_parent_username: 'top_vendor',
    channel_info: {
      is_multi_key: true,
      multi_key_size: 2,
    },
    ...overrides,
  })
}

beforeEach(() => {
  useAuthStore.setState({
    auth: {
      ...originalAuth,
      user: { id: 2, username: 'top_vendor', role: ROLE.ADMIN },
    },
  })
})

afterEach(() => {
  cleanup()
  useAuthStore.setState({ auth: originalAuth })
  vi.restoreAllMocks()
})

test('top-level supplier sees test, edit models, fetch models, and status toggle on a sub-account channel', async () => {
  const getSpy = vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, message: '', time: 0.25 },
  })
  const channel = createSubAccountChannel()
  const user = userEvent.setup()

  renderWithRouter(
    <DataTableRowActions row={{ original: channel } as Row<Channel>} />
  )

  expect(
    await screen.findByRole('button', { name: 'Edit Models' })
  ).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Edit' })).not.toBeInTheDocument()
  expect(
    screen.getByRole('button', { name: 'Test Connection' })
  ).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'Sync Logs' })).toHaveAttribute(
    'href',
    '/usage-logs/sync?channelId=42'
  )
  expect(screen.getByRole('button', { name: 'Disable' })).toBeInTheDocument()

  await user.click(screen.getByRole('button', { name: 'Test Connection' }))
  await vi.waitFor(() =>
    expect(getSpy).toHaveBeenCalledWith(
      '/api/channel/test/42',
      expect.any(Object)
    )
  )

  await user.click(screen.getByRole('button', { name: 'Open menu' }))
  expect(
    await screen.findByRole('menuitem', { name: 'Test Connection' })
  ).toBeVisible()
  expect(
    await screen.findByRole('menuitem', { name: 'Fetch Models' })
  ).toBeVisible()
  expect(
    screen.queryByRole('menuitem', { name: 'Query Balance' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('menuitem', { name: 'Upstream Updates' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('menuitem', { name: 'Copy Channel' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('menuitem', { name: 'Manage Keys' })
  ).not.toBeInTheDocument()
})

test('top-level supplier edits only the model list of a sub-account channel through Edit Models dialog', async () => {
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/models') {
      return {
        data: {
          success: true,
          data: [{ id: 'gpt-4o' }, { id: 'gpt-4o-mini' }, { id: 'gpt-4.1' }],
        },
      }
    }
    throw new Error(`Unexpected GET ${url}`)
  })
  const putSpy = vi.spyOn(api, 'put').mockResolvedValue({
    data: {
      success: true,
      message: '',
      data: createSubAccountChannel({ models: 'gpt-4o,gpt-4o-mini,gpt-4.1' }),
    },
  })

  const channel = createSubAccountChannel()
  const user = userEvent.setup()

  renderWithRouter(
    <>
      <DataTableRowActions row={{ original: channel } as Row<Channel>} />
      <ChannelsDialogs />
    </>
  )

  await user.click(await screen.findByRole('button', { name: 'Edit Models' }))

  expect(
    await screen.findByRole('heading', { name: 'Edit Models' })
  ).toBeVisible()
  expect(screen.getByText('Current models: 2')).toBeVisible()

  const input = screen.getByLabelText('Models')
  await user.type(input, 'gpt-4.1{Enter}')

  await vi.waitFor(() =>
    expect(screen.getByText('Current models: 3')).toBeVisible()
  )

  await user.click(screen.getByRole('button', { name: 'Save Models' }))

  await vi.waitFor(() =>
    expect(putSpy).toHaveBeenCalledWith(
      '/api/channel/',
      { id: 42, models: 'gpt-4o,gpt-4o-mini,gpt-4.1' },
      expect.any(Object)
    )
  )
})
