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
  RouterProvider,
} from '@tanstack/react-router'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import type { Channel } from '../../types'
import { ChannelsProvider } from '../channels-provider'
import { ChannelsTable } from '../channels-table'

const i18n = createInstance()
await i18n.init({
  lng: 'en',
  resources: { en: { translation: {} } },
  initAsync: false,
})
const clients: QueryClient[] = []

function channel(name: string): Channel {
  return {
    id: 3,
    type: 1,
    key: '',
    status: 1,
    name,
    created_time: 0,
    test_time: 0,
    response_time: 0,
    other: '',
    balance: 0,
    balance_updated_time: 0,
    models: 'gpt-4o',
    group: 'vip',
    used_quota: 0,
    other_info: '',
    remark: '',
    max_input_tokens: 0,
    channel_info: {
      is_multi_key: false,
      multi_key_size: 0,
      multi_key_polling_index: 0,
      multi_key_mode: 'random',
    },
    settings: '{}',
  }
}

beforeEach(() => {
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  localStorage.clear()
})

afterEach(() => {
  cleanup()
  localStorage.clear()
  clients.splice(0).forEach((client) => client.clear())
  vi.restoreAllMocks()
})

async function renderChannelsPage(
  searchGate: () => Promise<void>,
  entry = '/channels/?filter=prod&group=%5B%22vip%22%5D&status=%5B%22enabled%22%5D&model=gpt-4o'
) {
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/channel/search' || url === '/api/channel') {
      await searchGate()
      return {
        data: {
          success: true,
          data: {
            items: [channel('prod')],
            total: 25,
            type_counts: {},
            azure_regions: ['eastus', 'westus'],
            dispatch_downstreams: ['man', 'noahgrape'],
            creator_usernames: ['alice', 'bob', 'sky_sub'],
            creator_parents: { sky_sub: 'alice' },
          },
        },
      }
    }
    return { data: { success: true, data: ['vip'] } }
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  const root = createRootRoute()
  const auth = createRoute({
    getParentRoute: () => root,
    id: '_authenticated',
  })
  const channelsRoute = createRoute({
    getParentRoute: () => auth,
    path: 'channels/',
    component: () => (
      <ChannelsProvider>
        <ChannelsTable />
      </ChannelsProvider>
    ),
  })
  const initialEntry = entry
  const router = createRouter({
    routeTree: root.addChildren([auth.addChildren([channelsRoute])]),
    history: createMemoryHistory({ initialEntries: [initialEntry] }),
  })
  await router.load()
  render(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </I18nextProvider>
  )
  expect((await screen.findAllByText('prod')).length).toBeGreaterThan(0)
  return get
}

it('refetches the channel list with the current filters and marks Refresh busy while it runs', async () => {
  let gate = Promise.resolve()
  const get = await renderChannelsPage(() => gate)
  const searchCalls = () =>
    get.mock.calls.filter(([url]) => url === '/api/channel/search')
  const refresh = screen.getByRole('button', { name: 'Refresh' })
  expect(searchCalls()).toHaveLength(1)
  expect(refresh).toHaveAttribute('aria-busy', 'false')

  let release!: () => void
  gate = new Promise((resolve) => {
    release = resolve
  })
  refresh.focus()
  await userEvent.setup().keyboard('{Enter}')

  await waitFor(() => expect(searchCalls()).toHaveLength(2))
  expect(searchCalls()[1][1]?.params).toEqual(searchCalls()[0][1]?.params)
  expect(refresh).toHaveAttribute('aria-busy', 'true')
  release()
  await waitFor(() => expect(refresh).toHaveAttribute('aria-busy', 'false'))
})

it('sends a target site ID alongside existing search filters and clears it', async () => {
  const get = await renderChannelsPage(() => Promise.resolve())
  const user = userEvent.setup()
  const field = screen.getByRole('textbox', {
    name: 'Filter by target site ID...',
  })
  await user.type(field, '182533')
  await waitFor(() =>
    expect(
      get.mock.calls
        .filter(([url]) => url === '/api/channel/search')
        .at(-1)?.[1]?.params
    ).toMatchObject({
      target_id: '182533',
      keyword: 'prod',
      model: 'gpt-4o',
    })
  )
  await user.clear(field)
  await waitFor(() =>
    expect(
      get.mock.calls
        .filter(([url]) => url === '/api/channel/search')
        .at(-1)?.[1]?.params
    ).toMatchObject({ target_id: '' })
  )
})

it('combines multiple regions and tiers, resets pagination, and clears selections', async () => {
  const get = await renderChannelsPage(
    () => Promise.resolve(),
    '/channels/?page=2'
  )
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Region' }))
  await user.click(screen.getByRole('option', { name: 'westus' }))
  await user.click(screen.getByRole('option', { name: 'eastus' }))
  await user.keyboard('{Escape}')
  await waitFor(() =>
    expect(
      get.mock.calls
        .filter(([url]) => url === '/api/channel/search')
        .at(-1)?.[1]?.params
    ).toMatchObject({ azure_region: 'westus,eastus', p: 1 })
  )
  const tierButton = screen.getByRole('button', { name: 'Azure tier' })
  tierButton.focus()
  await user.keyboard('{Enter}')
  await user.type(screen.getByRole('combobox'), 'Tier 2')
  await user.keyboard('{ArrowDown}{Enter}{Escape}')
  await waitFor(() =>
    expect(
      get.mock.calls
        .filter(([url]) => url === '/api/channel/search')
        .at(-1)?.[1]?.params
    ).toMatchObject({ azure_region: 'westus,eastus', azure_tier: '2', p: 1 })
  )
  await user.click(screen.getByRole('button', { name: /Azure tier.*Tier 2/ }))
  await user.clear(screen.getByRole('combobox'))
  await user.click(screen.getByRole('option', { name: 'PTU' }))
  await user.keyboard('{Escape}')
  await waitFor(() =>
    expect(
      get.mock.calls
        .filter(([url]) => url === '/api/channel/search')
        .at(-1)?.[1]?.params
    ).toMatchObject({
      azure_region: 'westus,eastus',
      azure_tier: '2,ptu',
      p: 1,
    })
  )
  await user.click(
    screen.getByRole('button', { name: /Region.*eastus.*westus/ })
  )
  await user.click(screen.getByRole('option', { name: 'westus' }))
  await user.keyboard('{Escape}')
  await waitFor(() =>
    expect(
      get.mock.calls
        .filter(([url]) => url === '/api/channel/search')
        .at(-1)?.[1]?.params
    ).toMatchObject({ azure_region: 'eastus', azure_tier: '2,ptu', p: 1 })
  )
  await user.click(screen.getByRole('button', { name: 'Reset' }))
  await waitFor(() => expect(get.mock.calls.at(-1)?.[0]).toBe('/api/channel'))
  expect(screen.getByRole('button', { name: 'Region' })).toBeVisible()
  expect(screen.getByRole('button', { name: 'Azure tier' })).toBeVisible()
})

it('restores multiple regions and tiers from the URL and retains unavailable selections', async () => {
  const get = await renderChannelsPage(
    () => Promise.resolve(),
    '/channels/?azure_region=%5B%22swedencentral%22,%22eastus%22%5D&azure_tier=%5B%222%22,%22ptu%22%5D'
  )
  expect(
    get.mock.calls.filter(([url]) => url === '/api/channel/search').at(-1)?.[1]
      ?.params
  ).toMatchObject({ azure_region: 'swedencentral,eastus', azure_tier: '2,ptu' })
  expect(
    screen.getByRole('button', { name: /Region.*eastus.*swedencentral/ })
  ).toBeVisible()
  expect(
    screen.getByRole('button', { name: /Azure tier.*Tier 2.*PTU/ })
  ).toBeVisible()
})

it('filters by primary vendors, masks labels when hidden, and resets cleanly', async () => {
  const get = await renderChannelsPage(
    () => Promise.resolve(),
    '/channels/?page=2'
  )
  const user = userEvent.setup()

  await user.click(screen.getByRole('button', { name: 'Primary vendor' }))
  expect(
    screen.getAllByRole('option').map((option) => option.textContent?.trim())
  ).toEqual(['alice', 'bob'])
  await user.click(screen.getByRole('option', { name: 'bob' }))
  await user.click(screen.getByRole('option', { name: 'alice' }))
  await user.keyboard('{Escape}')

  await waitFor(() =>
    expect(
      get.mock.calls
        .filter(([url]) => url === '/api/channel/search')
        .at(-1)?.[1]?.params
    ).toMatchObject({ creator_parent_username: 'bob,alice', p: 1 })
  )
  expect(
    screen.getByRole('button', { name: /Primary vendor.*alice.*bob/ })
  ).toBeVisible()

  await user.click(screen.getByRole('button', { name: 'Hide' }))
  expect(
    screen.getByRole('button', { name: /Primary vendor.*••••.*••••/ })
  ).toBeVisible()
  expect(
    screen.queryByRole('button', { name: /Primary vendor.*alice/ })
  ).not.toBeInTheDocument()

  await user.click(screen.getByRole('button', { name: 'Reset' }))
  await waitFor(() => expect(get.mock.calls.at(-1)?.[0]).toBe('/api/channel'))
  expect(screen.getByRole('button', { name: 'Primary vendor' })).toBeVisible()
})

it('separates secondary vendors from primary vendors, narrows by primary, and masks when hidden', async () => {
  const get = await renderChannelsPage(
    () => Promise.resolve(),
    '/channels/?page=1'
  )
  const user = userEvent.setup()

  await user.click(screen.getByRole('button', { name: 'Secondary vendor' }))
  const options = screen
    .getAllByRole('option')
    .map((option) => option.textContent?.trim())
  expect(options).toEqual(['alice / sky_sub'])

  await user.click(screen.getByRole('option', { name: 'alice / sky_sub' }))
  await user.keyboard('{Escape}')

  await waitFor(() =>
    expect(
      get.mock.calls
        .filter(([url]) => url === '/api/channel/search')
        .at(-1)?.[1]?.params
    ).toMatchObject({ creator_username: 'sky_sub', p: 1 })
  )
  expect(
    screen.getByRole('button', { name: /Secondary vendor.*alice \/ sky_sub/ })
  ).toBeVisible()

  await user.click(screen.getByRole('button', { name: 'Hide' }))
  expect(
    screen.queryByRole('button', { name: /sky_sub/ })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: /alice/ })
  ).not.toBeInTheDocument()
  expect(
    screen.getByRole('button', { name: /Secondary vendor.*••••/ })
  ).toBeVisible()
})

it('restores selected primary and secondary vendors from the URL including values absent from the current options', async () => {
  const get = await renderChannelsPage(
    () => Promise.resolve(),
    '/channels/?creator_parent_username=%5B%22charlie%22,%22alice%22%5D&creator_username=%5B%22sky_sub%22%5D'
  )
  expect(
    get.mock.calls.filter(([url]) => url === '/api/channel/search').at(-1)?.[1]
      ?.params
  ).toMatchObject({
    creator_parent_username: 'charlie,alice',
    creator_username: 'sky_sub',
  })
  expect(
    screen.getByRole('button', { name: /Primary vendor.*alice.*charlie/ })
  ).toBeVisible()
  expect(
    screen.getByRole('button', { name: /Secondary vendor.*alice \/ sky_sub/ })
  ).toBeVisible()
})

it('combines downstream site and downstream status filters, resets pagination, and clears selections', async () => {
  const get = await renderChannelsPage(
    () => Promise.resolve(),
    '/channels/?page=2'
  )
  const user = userEvent.setup()

  expect(
    screen.queryByRole('columnheader', { name: /dispatch_downstream/i })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('columnheader', { name: /dispatch_status/i })
  ).not.toBeInTheDocument()

  await user.click(screen.getByRole('button', { name: 'Downstream site' }))
  await user.click(screen.getByRole('option', { name: 'man' }))
  await user.click(screen.getByRole('option', { name: 'noahgrape' }))
  await user.keyboard('{Escape}')
  await waitFor(() =>
    expect(
      get.mock.calls
        .filter(([url]) => url === '/api/channel/search')
        .at(-1)?.[1]?.params
    ).toMatchObject({ dispatch_downstream: 'man,noahgrape', p: 1 })
  )

  const statusButton = screen.getByRole('button', { name: 'Downstream status' })
  statusButton.focus()
  await user.keyboard('{Enter}')
  await user.type(screen.getByRole('combobox'), 'Disabled')
  await user.keyboard('{ArrowDown}{Enter}{Escape}')
  await waitFor(() =>
    expect(
      get.mock.calls
        .filter(([url]) => url === '/api/channel/search')
        .at(-1)?.[1]?.params
    ).toMatchObject({
      dispatch_downstream: 'man,noahgrape',
      dispatch_status: 'disabled',
      p: 1,
    })
  )

  await user.click(
    screen.getByRole('button', { name: /Downstream status.*Disabled/ })
  )
  await user.clear(screen.getByRole('combobox'))
  await user.click(screen.getByRole('option', { name: 'Enabled' }))
  await user.keyboard('{Escape}')
  await waitFor(() =>
    expect(
      get.mock.calls
        .filter(([url]) => url === '/api/channel/search')
        .at(-1)?.[1]?.params
    ).toMatchObject({
      dispatch_downstream: 'man,noahgrape',
      dispatch_status: 'disabled,enabled',
      p: 1,
    })
  )

  await user.click(
    screen.getByRole('button', { name: /Downstream site.*man.*noahgrape/ })
  )
  await user.click(screen.getByRole('option', { name: 'noahgrape' }))
  await user.keyboard('{Escape}')
  await waitFor(() =>
    expect(
      get.mock.calls
        .filter(([url]) => url === '/api/channel/search')
        .at(-1)?.[1]?.params
    ).toMatchObject({
      dispatch_downstream: 'man',
      dispatch_status: 'disabled,enabled',
      p: 1,
    })
  )

  await user.click(screen.getByRole('button', { name: 'Reset' }))
  await waitFor(() => expect(get.mock.calls.at(-1)?.[0]).toBe('/api/channel'))
  expect(screen.getByRole('button', { name: 'Downstream site' })).toBeVisible()
  expect(
    screen.getByRole('button', { name: 'Downstream status' })
  ).toBeVisible()
})

it('restores downstream site and status filters from the URL and retains unavailable sites', async () => {
  const get = await renderChannelsPage(
    () => Promise.resolve(),
    '/channels/?dispatch_downstream=%5B%22legacy-site%22,%22man%22%5D&dispatch_status=%5B%22disabled%22,%22paused%22%5D'
  )
  expect(
    get.mock.calls.filter(([url]) => url === '/api/channel/search').at(-1)?.[1]
      ?.params
  ).toMatchObject({
    dispatch_downstream: 'legacy-site,man',
    dispatch_status: 'disabled,paused',
  })
  expect(
    screen.getByRole('button', { name: /Downstream site.*legacy-site.*man/ })
  ).toBeVisible()
  expect(
    screen.getByRole('button', { name: /Downstream status.*Disabled.*Paused/ })
  ).toBeVisible()
})
