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
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test } from 'vitest'

import { channelSchema, type Channel } from '../../types'
import { useChannelsColumns } from '../channels-columns'
import { ChannelsProvider, useChannels } from '../channels-provider'

function ChannelName(props: { channel: Channel }) {
  const { setSensitiveVisible } = useChannels()
  const table = useReactTable({
    data: [props.channel],
    columns: useChannelsColumns({ enableSelection: false }),
    getCoreRowModel: getCoreRowModel(),
  })
  const cell = table
    .getRowModel()
    .rows[0]?.getAllCells()
    .find((item) => item.column.id === 'name')
  return (
    <>
      <button type="button" onClick={() => setSensitiveVisible(false)}>
        Hide sensitive details
      </button>
      {cell ? flexRender(cell.column.columnDef.cell, cell.getContext()) : null}
    </>
  )
}

function renderName(
  duplicate?: boolean,
  ids?: number[],
  username = 'uploader_alice'
) {
  const channel = channelSchema.parse({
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
  })
  const client = new QueryClient()
  return render(
    <QueryClientProvider client={client}>
      <ChannelsProvider>
        <ChannelName channel={channel} />
      </ChannelsProvider>
    </QueryClientProvider>
  )
}

afterEach(() => localStorage.clear())

test('uploader username replaces the type next to the name and duplicate numbers remain', () => {
  renderName(true, [39842, 39843])
  expect(screen.getByText('uploader_alice')).toBeVisible()
  expect(screen.queryByText('OpenAI')).not.toBeInTheDocument()
  expect(screen.getByText('Duplicate key: 39842, 39843')).toBeVisible()
})

test('a duplicate key shows a warning next to the channel and explains the match by keyboard', async () => {
  renderName(true)
  expect(screen.getByText('New channel')).toBeVisible()
  const badge = screen.getByText('Duplicate key')
  expect(badge).toBeVisible()
  const user = userEvent.setup()
  await user.tab()
  await user.tab()
  expect(
    await screen.findByText(
      'This channel shares a key with another channel in the database.'
    )
  ).toBeVisible()
})

test.each([false, undefined])(
  'a channel with duplicate flag %s has no duplicate warning',
  (duplicate) => {
    renderName(duplicate)
    expect(screen.getByText('New channel')).toBeVisible()
    expect(screen.queryByText('Duplicate key')).not.toBeInTheDocument()
  }
)

test('missing uploader is shown as unknown instead of inferred from channel type', () => {
  renderName(false, undefined, '')
  expect(screen.getByText('Unknown')).toBeVisible()
  expect(screen.queryByText('OpenAI')).not.toBeInTheDocument()
})

test('hiding sensitive details masks the uploader and duplicate channel numbers', async () => {
  renderName(true, [39842])
  await userEvent
    .setup()
    .click(screen.getByRole('button', { name: 'Hide sensitive details' }))
  expect(screen.queryByText('uploader_alice')).not.toBeInTheDocument()
  expect(screen.queryByText('Duplicate key: 39842')).not.toBeInTheDocument()
  expect(screen.queryByTitle('uploader_alice')).not.toBeInTheDocument()
})

test('a long uploader username is preserved in the label tooltip', () => {
  const username = 'uploader_with_a_long_username_0123456789'
  renderName(false, undefined, username)
  expect(screen.getByTitle(username)).toBeVisible()
})

