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

const name = 'mang-test-private-name'
const raw = JSON.stringify([
  { ds: 'noahgrape', g: 'azure', rid: 123, st: 'ok', usd: 1.5, name },
  {
    ds: 'noahgrape',
    g: 'openai',
    rid: 122,
    st: 'dead',
    name: `${name}-old`,
    old: 1,
    err: `Failed ${name}`,
    rsn: `Disabled ${name}`,
  },
])

let queryClient: QueryClient
const render = (ui: ReactNode) =>
  renderUI(<QueryClientProvider client={queryClient}>{ui}</QueryClientProvider>)
beforeEach(() => {
  queryClient = new QueryClient({
    defaultOptions: { mutations: { retry: false } },
  })
  useAuthStore.getState().auth.reset()
})
afterEach(() => {
  queryClient.clear()
  vi.restoreAllMocks()
  useAuthStore.getState().auth.reset()
})

test.each([ROLE.USER, ROLE.ADMIN])(
  'role %s sees dispatch status and IDs without current or historical names',
  async (role) => {
    useAuthStore.getState().auth.setUser({ id: 2, username: 'viewer', role })
    render(<DispatchInfoCell channelId={1} raw={raw} />)
    expect(screen.getByText('noahgrape/azure #123:ok $1.5')).toBeVisible()
    expect(document.body).not.toHaveTextContent(name)
    expect(screen.queryByTitle(new RegExp(name))).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Re-push' })
    ).not.toBeInTheDocument()
    await userEvent
      .setup()
      .hover(screen.getByText('noahgrape/openai #122:dead'))
    expect(await screen.findByText('ID: 122')).toBeVisible()
    expect(document.body).not.toHaveTextContent(name)
  }
)

test('root sees names and changing to admin removes names from an already mounted cell', () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
  render(<DispatchInfoCell channelId={1} raw={raw} />)
  expect(
    screen.getByText(`noahgrape/azure #123:ok $1.5 · ${name}`)
  ).toBeVisible()
  expect(
    screen.getByText(`noahgrape/openai #122:dead · ${name}-old`)
  ).toBeVisible()
  act(() =>
    useAuthStore
      .getState()
      .auth.setUser({ id: 2, username: 'admin', role: ROLE.ADMIN })
  )
  expect(document.body).not.toHaveTextContent(name)
  expect(screen.queryByTitle(new RegExp(name))).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Re-push' })
  ).not.toBeInTheDocument()
})

test('root confirms one re-push and cannot submit again while the request is pending', async () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
  let finish!: (value: { data: { success: boolean } }) => void
  const post = vi.spyOn(api, 'post').mockImplementation(
    () =>
      new Promise((resolve) => {
        finish = resolve
      })
  )
  const user = userEvent.setup()
  render(<DispatchInfoCell channelId={42} raw={raw} />)
  const repush = screen.getAllByRole('button', { name: 'Re-push' })[0]
  expect(repush).toHaveClass('shrink-0')
  expect(repush.parentElement).toHaveClass('max-w-full', 'min-w-0')
  await user.click(screen.getAllByRole('button', { name: 'Re-push' })[0])
  const dialog = await screen.findByRole('alertdialog')
  expect(dialog).toHaveTextContent('noahgrape')
  expect(dialog).toHaveTextContent('azure')
  expect(post).not.toHaveBeenCalled()
  await user.click(within(dialog).getByRole('button', { name: 'Re-push' }))
  expect(within(dialog).getByRole('button', { name: 'Re-push' })).toBeDisabled()
  expect(within(dialog).getByRole('button', { name: 'Cancel' })).toBeDisabled()
  expect(post).toHaveBeenCalledOnce()
  expect(post).toHaveBeenCalledWith(
    '/api/channel/42/repush',
    { downstream: 'noahgrape', downstream_group: 'azure' },
    expect.any(Object)
  )
  await act(async () => finish({ data: { success: true } }))
  expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
})

test('root can retry a failed re-push without losing the selected target', async () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValueOnce({
      data: { success: false, message: 'Invalid parameters' },
    })
    .mockResolvedValueOnce({ data: { success: true } })
  const user = userEvent.setup()
  render(<DispatchInfoCell channelId={42} raw={raw} />)
  await user.click(screen.getAllByRole('button', { name: 'Re-push' })[0])
  const dialog = await screen.findByRole('alertdialog')
  await user.click(within(dialog).getByRole('button', { name: 'Re-push' }))
  expect(dialog).toBeVisible()
  expect(within(dialog).getByRole('button', { name: 'Re-push' })).toBeEnabled()
  await user.click(within(dialog).getByRole('button', { name: 'Re-push' }))
  expect(post).toHaveBeenCalledTimes(2)
  expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
})

test('unknown user cannot see names from a legacy unstructured dispatch value', () => {
  render(<DispatchInfoCell channelId={1} raw={`noahgrape:ok · ${name}`} />)
  expect(document.body).not.toHaveTextContent(name)
  expect(screen.getByText('-')).toBeVisible()
})

test('legacy waiting remains visible without a user', () => {
  render(<DispatchInfoCell channelId={1} raw='waiting' />)
  expect(screen.getByText('waiting')).toBeVisible()
})
