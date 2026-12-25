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
  flexRender,
  getCoreRowModel,
  useReactTable,
} from '@tanstack/react-table'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, test } from 'vitest'

import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { channelSchema, type Channel } from '../../types'
import { useChannelsColumns } from '../channels-columns'
import { ChannelsProvider, useChannels } from '../channels-provider'

function ChannelNameAndVendor(props: { channel: Channel }) {
  const { setSensitiveVisible } = useChannels()
  const columns = useChannelsColumns({ enableSelection: false })
  const table = useReactTable({
    data: [props.channel],
    columns,
    getCoreRowModel: getCoreRowModel(),
  })
  const headers = table.getHeaderGroups()[0]?.headers ?? []
  const cells = table.getRowModel().rows[0]?.getAllCells() ?? []
  const nameCell = cells.find((item) => item.column.id === 'name')
  const vendorCell = cells.find((item) => item.column.id === 'creator_username')
  const vendorHeader = headers.find(
    (item) => item.column.id === 'creator_username'
  )
  return (
    <>
      <button type='button' onClick={() => setSensitiveVisible(false)}>
        Hide sensitive details
      </button>
      <table>
        <thead>
          <tr>
            {headers.map((header) => (
              <th
                key={header.id}
                data-column-id={header.column.id}
                data-sortable={String(header.column.getCanSort())}
                data-size={String(header.column.getSize())}
                data-min-size={
                  header.column.columnDef.minSize !== undefined
                    ? String(header.column.columnDef.minSize)
                    : undefined
                }
                data-resizable={String(header.column.getCanResize())}
              >
                {flexRender(
                  header.column.columnDef.header,
                  header.getContext()
                )}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          <tr>
            <td data-testid='name-cell'>
              {nameCell
                ? flexRender(
                    nameCell.column.columnDef.cell,
                    nameCell.getContext()
                  )
                : null}
            </td>
            <td
              data-testid='vendor-cell'
              aria-label={
                typeof vendorHeader?.column.columnDef.header === 'string'
                  ? vendorHeader.column.columnDef.header
                  : undefined
              }
            >
              {vendorCell
                ? flexRender(
                    vendorCell.column.columnDef.cell,
                    vendorCell.getContext()
                  )
                : null}
            </td>
          </tr>
        </tbody>
      </table>
    </>
  )
}

function renderChannelRow(
  duplicate?: boolean,
  ids?: number[],
  username: string | null | undefined = 'uploader_alice',
  extra?: Partial<Channel>
) {
  const channel = {
    ...channelSchema.parse({
      id: 1,
      type: 1,
      key: '',
      name: 'New channel',
      status: 1,
      created_time: 1,
      test_time: 0,
      response_time: 0,
      balance_updated_time: 0,
      key_duplicate: duplicate,
      key_duplicate_ids: ids,
      creator_username: username,
    }),
    ...extra,
  }
  const client = new QueryClient()
  return render(
    <QueryClientProvider client={client}>
      <ChannelsProvider>
        <ChannelNameAndVendor channel={channel} />
      </ChannelsProvider>
    </QueryClientProvider>
  )
}

beforeEach(() => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
})

afterEach(() => {
  localStorage.clear()
  useAuthStore.getState().auth.reset()
})

test('vendor is rendered in its own column after name while duplicate numbers stay in name', () => {
  renderChannelRow(true, [39842, 39843])
  const columnIds = screen
    .getAllByRole('columnheader')
    .map((th) => th.getAttribute('data-column-id'))
  expect(columnIds.indexOf('creator_username')).toBe(
    columnIds.indexOf('name') + 1
  )
  expect(columnIds.indexOf('dispatch_info')).toBe(
    columnIds.indexOf('creator_username') + 1
  )
  expect(columnIds.indexOf('last_sync_time')).toBe(
    columnIds.indexOf('dispatch_info') + 1
  )

  const lastSyncHeader = screen.getByRole('columnheader', {
    name: 'Last Synced',
  })
  expect(lastSyncHeader).toHaveAttribute('data-sortable', 'true')

  const vendorHeader = screen.getByRole('columnheader', { name: 'Vendor' })
  expect(vendorHeader).toHaveAttribute('data-sortable', 'false')
  expect(vendorHeader).toHaveAttribute('data-size', '160')
  expect(vendorHeader).toHaveAttribute('data-min-size', '100')
  expect(vendorHeader).toHaveAttribute('data-resizable', 'true')

  const dispatchHeader = screen.getByRole('columnheader', { name: 'Dispatch' })
  expect(dispatchHeader).toHaveAttribute('data-size', '360')
  expect(dispatchHeader).toHaveAttribute('data-min-size', '180')
  expect(dispatchHeader).toHaveAttribute('data-resizable', 'true')

  const actionsHeader = screen.getByRole('columnheader', { name: 'Actions' })
  expect(actionsHeader).toHaveAttribute('data-size', '184')
  expect(actionsHeader).toHaveAttribute('data-resizable', 'false')

  const nameCell = screen.getByTestId('name-cell')
  expect(within(nameCell).getByText('New channel')).toBeVisible()
  expect(
    within(nameCell).getByText('Duplicate key: 39842, 39843')
  ).toBeVisible()
  expect(within(nameCell).queryByText('uploader_alice')).not.toBeInTheDocument()
  expect(within(nameCell).queryByText('OpenAI')).not.toBeInTheDocument()

  const vendorCell = screen.getByTestId('vendor-cell')
  expect(within(vendorCell).getByText('uploader_alice')).toBeVisible()
})

test('a duplicate key shows a warning next to the channel and explains the match by keyboard', async () => {
  renderChannelRow(true)
  expect(screen.getByText('New channel')).toBeVisible()
  const badge = screen.getByText('Duplicate key')
  expect(badge).toBeVisible()
  const user = userEvent.setup()
  await user.tab()
  await user.tab()
  expect(
    await screen.findByText(
      'This channel shares a key with another channel of the same type in the database.'
    )
  ).toBeVisible()
})

test.each([false, undefined])(
  'a channel with duplicate flag %s has no duplicate warning',
  (duplicate) => {
    renderChannelRow(duplicate)
    expect(screen.getByText('New channel')).toBeVisible()
    expect(screen.queryByText('Duplicate key')).not.toBeInTheDocument()
  }
)

test.each([
  ['admin', ROLE.ADMIN],
  ['common user', ROLE.USER],
  ['anonymous', undefined],
])(
  'duplicate key warnings are hidden for %s even when duplicate fields are present',
  (_label, role) => {
    if (role === undefined) {
      useAuthStore.getState().auth.reset()
    } else {
      useAuthStore.getState().auth.setUser({ id: 2, username: 'viewer', role })
    }
    renderChannelRow(true, [39842, 39843])
    const nameCell = screen.getByTestId('name-cell')
    expect(within(nameCell).getByText('New channel')).toBeVisible()
    expect(
      within(nameCell).queryByText(/Duplicate key/)
    ).not.toBeInTheDocument()
  }
)

test('missing uploader is shown as unknown in the vendor column instead of inferred from channel type', () => {
  renderChannelRow(false, undefined, '')
  const vendorCell = screen.getByTestId('vendor-cell')
  expect(within(vendorCell).getByText('Unknown')).toBeVisible()
  expect(screen.queryByText('OpenAI')).not.toBeInTheDocument()
})

test('duplicate key badge shows owner usernames alongside matching channel IDs and masks them when hidden', async () => {
  renderChannelRow(true, [39842, 39843], 'uploader_alice', {
    key_duplicates: [
      {
        id: 39842,
        creator_username: 'sub_bob',
        creator_parent_username: 'uploader_bob',
      },
      { id: 39843, creator_username: '' },
    ],
  })
  const nameCell = screen.getByTestId('name-cell')
  expect(
    within(nameCell).getByText(
      'Duplicate key: 39842 (uploader_bob / sub_bob), 39843 (Unknown)'
    )
  ).toBeVisible()

  await userEvent
    .setup()
    .click(screen.getByRole('button', { name: 'Hide sensitive details' }))
  expect(within(nameCell).queryByText(/uploader_bob/)).not.toBeInTheDocument()
  expect(within(nameCell).getByText('Duplicate key: ••••')).toBeVisible()
})

test('hiding sensitive details masks the vendor column and duplicate channel numbers', async () => {
  renderChannelRow(true, [39842])
  await userEvent
    .setup()
    .click(screen.getByRole('button', { name: 'Hide sensitive details' }))
  expect(screen.queryByText('uploader_alice')).not.toBeInTheDocument()
  expect(screen.queryByText('Duplicate key: 39842')).not.toBeInTheDocument()
  expect(screen.queryByTitle('uploader_alice')).not.toBeInTheDocument()
  expect(
    within(screen.getByTestId('vendor-cell')).getByText('••••')
  ).toBeVisible()
})

test('a long uploader username is preserved in the vendor column label tooltip', () => {
  const username = 'uploader_with_a_long_username_0123456789'
  renderChannelRow(false, undefined, username)
  expect(
    within(screen.getByTestId('vendor-cell')).getByTitle(username)
  ).toBeVisible()
})

test('tag aggregate row leaves the vendor column empty', () => {
  renderChannelRow(false, undefined, 'uploader_alice', {
    children: [],
  } as Partial<Channel>)
  expect(screen.getByTestId('vendor-cell')).toBeEmptyDOMElement()
})

test('sub-account vendor displays parent and child relationship and masks both when hidden', async () => {
  renderChannelRow(false, undefined, 'sky_sub', {
    creator_parent_username: 'sky',
  })
  const vendorCell = screen.getByTestId('vendor-cell')
  expect(within(vendorCell).getByText('sky')).toBeVisible()
  expect(within(vendorCell).getByText('sky_sub')).toBeVisible()
  expect(within(vendorCell).getByTitle('sky / sky_sub')).toBeVisible()

  await userEvent
    .setup()
    .click(screen.getByRole('button', { name: 'Hide sensitive details' }))
  expect(within(vendorCell).queryByText('sky')).not.toBeInTheDocument()
  expect(within(vendorCell).queryByText('sky_sub')).not.toBeInTheDocument()
  expect(
    within(vendorCell).queryByTitle('sky / sky_sub')
  ).not.toBeInTheDocument()
  expect(within(vendorCell).getByText('••••')).toBeVisible()
})
