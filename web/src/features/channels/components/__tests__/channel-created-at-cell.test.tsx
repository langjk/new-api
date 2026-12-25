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
import { act, cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18next from 'i18next'
import { afterEach, describe, expect, test, vi } from 'vitest'

import enLocale from '@/i18n/locales/en.json'
import zhLocale from '@/i18n/locales/zh.json'
import { formatTimestampToDate } from '@/lib/format'

import { CHANNEL_STATUS } from '../../constants'
import { channelSchema, type Channel } from '../../types'
import { useChannelsColumns } from '../channels-columns'
import { ChannelsProvider } from '../channels-provider'

function buildChannel(overrides: Partial<Channel>): Channel {
  return channelSchema.parse({
    id: 1,
    type: 41,
    key: 'test-key',
    name: 'Vertex AI',
    status: CHANNEL_STATUS.ENABLED,
    created_time: 1_700_000_000,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 0,
    other_info: '',
    ...overrides,
  })
}

function CreatedAtColumnHarness(props: { channel: Channel }) {
  const table = useReactTable({
    data: [props.channel],
    columns: useChannelsColumns({ enableSelection: false }),
    getCoreRowModel: getCoreRowModel(),
  })
  const cell = table
    .getRowModel()
    .rows[0]?.getAllCells()
    .find((item) => item.column.id === 'created_time')

  return cell ? flexRender(cell.column.columnDef.cell, cell.getContext()) : null
}

function renderCreatedAtCell(channel: Channel) {
  const queryClient = new QueryClient()
  return render(
    <QueryClientProvider client={queryClient}>
      <ChannelsProvider>
        <CreatedAtColumnHarness channel={channel} />
      </ChannelsProvider>
    </QueryClientProvider>
  )
}

afterEach(async () => {
  cleanup()
  vi.useRealTimers()
  if (i18next.language !== 'en') {
    await act(async () => {
      await i18next.changeLanguage('en')
    })
  }
})

describe('ChannelCreatedAtCell in created_time column', () => {
  test('renders survival time above created timestamp for an enabled channel and updates after one minute', () => {
    const createdTime = 1_700_000_000
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] })
    vi.setSystemTime((createdTime + 18 * 3600 + 36 * 60) * 1000)

    const { container } = renderCreatedAtCell(
      buildChannel({
        created_time: createdTime,
        status: CHANNEL_STATUS.ENABLED,
      })
    )

    const survivalEl = screen.getByText('Alive 18h 36m')
    const createdEl = screen.getByText(formatTimestampToDate(createdTime))
    expect(survivalEl).toBeVisible()
    expect(createdEl).toBeVisible()
    expect(
      survivalEl.compareDocumentPosition(createdEl) &
        Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()
    expect(container.firstElementChild).toHaveClass('flex-col')

    act(() => {
      vi.advanceTimersByTime(60_000)
    })

    expect(screen.getByText('Alive 18h 37m')).toBeVisible()
  })

  test('freezes survival time at status_time for disabled channels and shows disabled timestamp in tooltip', async () => {
    const createdTime = 1_700_000_000
    const disabledAt = createdTime + 2 * 86400 + 5 * 3600
    const channel = buildChannel({
      created_time: createdTime,
      status: CHANNEL_STATUS.AUTO_DISABLED,
      other_info: JSON.stringify({
        status_reason: 'quota exhausted',
        status_time: disabledAt,
      }),
    })
    const user = userEvent.setup()

    renderCreatedAtCell(channel)

    const survivalEl = screen.getByText('Survived 2d 5h')
    expect(survivalEl).toBeVisible()
    expect(screen.getByText(formatTimestampToDate(createdTime))).toBeVisible()

    await user.hover(survivalEl)

    expect(
      await screen.findByText(
        `Disabled at ${formatTimestampToDate(disabledAt)}`
      )
    ).toBeVisible()
  })

  test('omits survival time when a disabled channel has no status_time', () => {
    const createdTime = 1_700_000_000

    renderCreatedAtCell(
      buildChannel({
        created_time: createdTime,
        status: CHANNEL_STATUS.MANUAL_DISABLED,
        other_info: '',
      })
    )

    expect(screen.getByText(formatTimestampToDate(createdTime))).toBeVisible()
    expect(screen.queryByText(/Alive|Survived/)).not.toBeInTheDocument()
  })

  test('renders nothing when created_time is zero', () => {
    const { container } = renderCreatedAtCell(
      buildChannel({
        created_time: 0,
        status: CHANNEL_STATUS.ENABLED,
      })
    )

    expect(container).toBeEmptyDOMElement()
  })

  test('localizes survival duration copy when language switches between English and Chinese', async () => {
    i18next.addResourceBundle(
      'en',
      'translation',
      enLocale.translation,
      true,
      true
    )
    i18next.addResourceBundle(
      'zhCN',
      'translation',
      zhLocale.translation,
      true,
      true
    )

    const createdTime = 1_700_000_000
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] })
    vi.setSystemTime((createdTime + 18 * 3600 + 36 * 60) * 1000)

    await act(async () => {
      await i18next.changeLanguage('zhCN')
    })

    renderCreatedAtCell(
      buildChannel({
        created_time: createdTime,
        status: CHANNEL_STATUS.ENABLED,
      })
    )

    expect(screen.getByText('存活 18小时36分')).toBeVisible()

    await act(async () => {
      await i18next.changeLanguage('en')
    })

    expect(screen.getByText('Alive 18h 36m')).toBeVisible()
  })
})
