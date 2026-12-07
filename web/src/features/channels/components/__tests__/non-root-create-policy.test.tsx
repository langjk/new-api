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
  RouterContextProvider,
} from '@tanstack/react-router'
import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { DEFAULT_CHANNEL_CREATE_PROVIDERS } from '../../lib/channel-create-policy'
import type { Channel } from '../../types'
import { ChannelsProvider } from '../channels-provider'
import { ChannelMutateDrawer } from '../drawers/channel-mutate-drawer'

const client = new QueryClient({
  defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
})
const originalAuth = useAuthStore.getState().auth

const existingChannel: Channel = {
  id: 99,
  name: 'own-openai',
  type: 1,
  key: '',
  other: '',
  other_info: '',
  remark: '',
  max_input_tokens: 0,
  status: 1,
  models: 'gpt-4o',
  group: 'default',
  base_url: 'https://api.openai.com',
  priority: 0,
  weight: 0,
  auto_ban: 1,
  setting: JSON.stringify({ proxy: 'socks5://1.1.1.1:1080' }),
  settings: '{}',
  channel_info: {
    is_multi_key: false,
    multi_key_size: 0,
    multi_key_polling_index: 0,
    multi_key_mode: 'polling',
  },
  response_time: 0,
  balance: 0,
  balance_updated_time: 0,
  used_quota: 0,
  created_time: 0,
  test_time: 0,
}

beforeEach(() => {
  client.clear()
  useAuthStore.setState({
    auth: {
      ...originalAuth,
      user: {
        id: 2,
        username: 'admin-uploader',
        role: ROLE.ADMIN,
        permissions: {
          admin_permissions: {
            channel: {
              read: true,
              operate: true,
              write: true,
              sensitive_write: true,
            },
          },
        },
      },
    },
  })
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/channel/create_policy') {
      return {
        data: {
          success: true,
          data: {
            restricted: true,
            max_batch_size: 100,
            providers: DEFAULT_CHANNEL_CREATE_PROVIDERS,
          },
        },
      }
    }
    if (url === '/api/channel/default_base_urls') {
      return {
        data: {
          success: true,
          data: {
            1: 'https://api.openai.com',
            14: 'https://api.anthropic.com',
            24: 'https://generativelanguage.googleapis.com',
          },
        },
      }
    }
    if (url === '/api/channel/99') {
      return { data: { success: true, data: existingChannel } }
    }
    if (url === '/api/channel/models') {
      return { data: { success: true, data: [{ id: 'gpt-4o' }] } }
    }
    if (url === '/api/group/') {
      return { data: { success: true, data: ['default'] } }
    }
    if (url === '/api/prefill_group') {
      return { data: { success: true, data: [] } }
    }
    throw new Error(`Unexpected GET ${url}`)
  })
})

afterEach(() => {
  cleanup()
  client.clear()
  useAuthStore.setState({ auth: originalAuth })
  vi.restoreAllMocks()
})

function renderDrawer(currentRow?: Channel | null) {
  const router = createRouter({
    routeTree: createRootRoute(),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  return render(
    <QueryClientProvider client={client}>
      <RouterContextProvider router={router}>
        <ChannelsProvider>
          <ChannelMutateDrawer
            open
            onOpenChange={vi.fn()}
            currentRow={currentRow}
          />
        </ChannelsProvider>
      </RouterContextProvider>
    </QueryClientProvider>
  )
}

test('non-root admin create flow restricts providers, shows allowed domains, hides restricted tabs/fields, and keeps model mapping + proxy', async () => {
  const user = userEvent.setup()
  renderDrawer()

  // Only whitelisted providers appear; non-whitelisted providers and Custom/Gateways tabs are hidden.
  expect(
    await screen.findByRole('option', { name: 'Azure Built-in #3' })
  ).toBeInTheDocument()
  expect(
    screen.getByRole('option', { name: 'OpenAI Built-in #1' })
  ).toBeInTheDocument()
  expect(
    screen.queryByRole('option', { name: /DeepSeek/i })
  ).not.toBeInTheDocument()
  expect(screen.queryByRole('tab', { name: 'Custom' })).not.toBeInTheDocument()
  expect(
    screen.queryByRole('tab', { name: 'Gateways' })
  ).not.toBeInTheDocument()

  // Select Azure and verify Allowed Base URLs card appears with domain rules
  // and Default API Version is prefilled and locked.
  await user.click(screen.getByRole('option', { name: 'Azure Built-in #3' }))
  expect(screen.getByText('Allowed Base URLs')).toBeInTheDocument()
  expect(screen.getByText('services.ai.azure.com')).toBeInTheDocument()
  expect(screen.getByText('openai.azure.com')).toBeInTheDocument()
  const azureApiVersion = screen.getByLabelText(/Default API Version/)
  expect(azureApiVersion).toHaveValue('2025-04-01-preview')
  expect(azureApiVersion).toBeDisabled()
  expect(azureApiVersion).toHaveAttribute('readonly')

  // Request & Response tab is hidden for non-root; Routing & Other stay visible.
  expect(
    screen.queryByRole('tab', { name: /Request & Response/ })
  ).not.toBeInTheDocument()

  // Routing & Mapping keeps Model Mapping and hides Priority / Weight.
  await user.click(screen.getByRole('tab', { name: /Routing & Mapping/ }))
  expect(screen.getByLabelText('Model Mapping')).toBeInTheDocument()
  expect(screen.queryByLabelText('Priority')).not.toBeInTheDocument()
  expect(screen.queryByLabelText('Weight')).not.toBeInTheDocument()

  // Other Settings keeps editable Proxy Address and hides HTTP/TLS/polling/upstream detection.
  await user.click(screen.getByRole('tab', { name: /Other Settings/ }))
  const proxyInput = screen.getByLabelText('Proxy Address')
  expect(proxyInput).toBeEnabled()
  expect(screen.queryByLabelText('HTTP Protocol')).not.toBeInTheDocument()
  expect(
    screen.queryByText('Skip Upstream TLS Verification')
  ).not.toBeInTheDocument()

  // Switch to AWS: Base URL input is forbidden/hidden.
  await user.click(screen.getByRole('button', { name: 'Change provider' }))
  await user.click(screen.getByRole('option', { name: 'AWS Built-in #33' }))
  expect(screen.queryByLabelText(/^Base URL/)).not.toBeInTheDocument()
})

test('non-root admin edit keeps groups read-only and root can change them', async () => {
  const groupsInput = () =>
    screen.findByRole('combobox', {
      name: 'Please Select user groups that can access this channel.',
    })

  renderDrawer(existingChannel)
  expect(await groupsInput()).toBeDisabled()
  expect(
    screen.getByText(
      'Only root can change groups. Contact root to start or move dispatch.'
    )
  ).toBeInTheDocument()

  cleanup()
  client.clear()
  const auth = useAuthStore.getState().auth
  useAuthStore.setState({
    auth: {
      ...auth,
      user: { id: 1, username: 'root', role: ROLE.SUPER_ADMIN },
    },
  })
  renderDrawer(existingChannel)
  expect(await groupsInput()).toBeEnabled()
  expect(
    screen.queryByText(
      'Only root can change groups. Contact root to start or move dispatch.'
    )
  ).not.toBeInTheDocument()
})

test('non-root admin edit locks API Key after creation and root can replace it', async () => {
  renderDrawer(existingChannel)
  expect(await screen.findByLabelText(/API Key/)).toBeDisabled()
  expect(
    screen.getByText('Channel key cannot be changed after channel creation')
  ).toBeInTheDocument()

  cleanup()
  client.clear()
  const auth = useAuthStore.getState().auth
  useAuthStore.setState({
    auth: {
      ...auth,
      user: { id: 1, username: 'root', role: ROLE.SUPER_ADMIN },
    },
  })
  renderDrawer(existingChannel)
  expect(await screen.findByLabelText(/API Key/)).toBeEnabled()
  expect(
    screen.queryByText('Channel key cannot be changed after channel creation')
  ).not.toBeInTheDocument()
})

test('non-root admin edit locks Proxy Address after creation', async () => {
  const user = userEvent.setup()
  renderDrawer(existingChannel)

  await user.click(await screen.findByRole('tab', { name: /Other Settings/ }))
  const proxyInput = screen.getByLabelText('Proxy Address')
  expect(proxyInput).toBeDisabled()
  expect(
    screen.getByText('Proxy cannot be changed after channel creation')
  ).toBeInTheDocument()
})
