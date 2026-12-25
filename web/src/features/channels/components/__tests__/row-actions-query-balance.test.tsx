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

import type { TaskPluginOption } from '../../api'
import { channelSchema, type Channel } from '../../types'
import { ChannelsProvider } from '../channels-provider'
import { DataTableRowActions } from '../data-table-row-actions'

const originalAuth = useAuthStore.getState().auth
const pluginOptions: TaskPluginOption[] = [
  { key: 'with-balance', name: 'With balance', models: [], balance: true },
  { key: 'no-balance', name: 'No balance', models: [], balance: false },
]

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
  return router
}

beforeEach(() => {
  useAuthStore.setState({
    auth: {
      ...originalAuth,
      user: { id: 1, username: 'root', role: ROLE.SUPER_ADMIN },
    },
  })
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/task_plugin_options') {
      return { data: { success: true, data: pluginOptions } }
    }
    throw new Error(`Unexpected GET ${url}`)
  })
})

afterEach(() => {
  cleanup()
  useAuthStore.setState({ auth: originalAuth })
  vi.restoreAllMocks()
})

test.each([
  { name: 'a built-in channel', type: 1, plugin: '', shown: true },
  {
    name: 'a plugin that reports one',
    type: 61,
    plugin: 'with-balance',
    shown: true,
  },
  {
    name: 'a plugin that does not',
    type: 61,
    plugin: 'no-balance',
    shown: false,
  },
  {
    // Without the bind permission the plugin is unknown; the server answers.
    name: 'a plugin, to an admin who cannot read plugins',
    type: 61,
    plugin: 'no-balance',
    admin: true,
    shown: true,
  },
])(
  '"Query Balance" follows whether $name can report a balance',
  async (item: {
    type: number
    plugin: string
    shown: boolean
    admin?: boolean
  }) => {
    if (item.admin) {
      useAuthStore.setState({
        auth: {
          ...originalAuth,
          user: { id: 2, username: 'admin', role: ROLE.ADMIN },
        },
      })
    }
    const channel: Channel = channelSchema.parse({
      id: 3,
      name: 'Channel',
      type: item.type,
      key: '',
      status: 1,
      created_time: 1,
      test_time: 0,
      response_time: 0,
      balance_updated_time: 0,
      setting: item.plugin
        ? JSON.stringify({ task_plugin_key: item.plugin })
        : '',
    })
    const user = userEvent.setup()
    renderWithRouter(
      <DataTableRowActions row={{ original: channel } as Row<Channel>} />
    )
    if (item.plugin && !item.admin) {
      await vi.waitFor(() =>
        expect(api.get).toHaveBeenCalledWith('/api/task_plugin_options')
      )
    }

    await user.click(await screen.findByRole('button', { name: 'Open menu' }))
    expect(
      await screen.findByRole('menuitem', { name: 'Test Connection' })
    ).toBeVisible()
    if (item.shown) {
      expect(
        await screen.findByRole('menuitem', { name: 'Query Balance' })
      ).toBeVisible()
    } else {
      expect(
        screen.queryByRole('menuitem', { name: 'Query Balance' })
      ).not.toBeInTheDocument()
    }
    if (item.admin) {
      expect(api.get).not.toHaveBeenCalledWith('/api/task_plugin_options')
    }
  }
)

test.each([
  { name: 'a standard channel for root', type: 1, shown: true },
  {
    name: 'a standard channel for a non-root admin',
    type: 1,
    admin: true,
    shown: false,
  },
  { name: 'an Advanced Custom channel for root', type: 58, shown: false },
])(
  '"Copy Channel" visibility matches role and type policy for $name',
  async (item: { type: number; admin?: boolean; shown: boolean }) => {
    if (item.admin) {
      useAuthStore.setState({
        auth: {
          ...originalAuth,
          user: { id: 2, username: 'admin', role: ROLE.ADMIN },
        },
      })
    }
    const channel: Channel = channelSchema.parse({
      id: 4,
      name: 'Channel',
      type: item.type,
      key: '',
      status: 1,
      created_time: 1,
      test_time: 0,
      response_time: 0,
      balance_updated_time: 0,
      setting: '',
    })
    const user = userEvent.setup()
    renderWithRouter(
      <DataTableRowActions row={{ original: channel } as Row<Channel>} />
    )

    await user.click(await screen.findByRole('button', { name: 'Open menu' }))
    expect(
      await screen.findByRole('menuitem', { name: 'Test Connection' })
    ).toBeVisible()
    if (item.shown) {
      expect(
        screen.getByRole('menuitem', { name: 'Copy Channel' })
      ).toBeVisible()
    } else {
      expect(
        screen.queryByRole('menuitem', { name: 'Copy Channel' })
      ).not.toBeInTheDocument()
    }
  }
)

test('one-click Sync Logs action links directly to sync logs filtered by channel ID', async () => {
  const channel: Channel = channelSchema.parse({
    id: 42,
    name: 'Gemini Channel',
    type: 24,
    key: '',
    status: 1,
    created_time: 1,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 0,
    setting: '',
  })
  const user = userEvent.setup()
  const router = renderWithRouter(
    <DataTableRowActions row={{ original: channel } as Row<Channel>} />
  )

  const syncLogsLink = await screen.findByRole('link', { name: 'Sync Logs' })
  expect(syncLogsLink).toHaveAttribute('href', '/usage-logs/sync?channelId=42')

  await user.click(syncLogsLink)
  await vi.waitFor(() => {
    expect(router.state.location.pathname).toBe('/usage-logs/sync')
    expect(router.state.location.searchStr).toBe('?channelId=42')
  })
})
