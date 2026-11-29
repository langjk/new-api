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
import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, test } from 'vitest'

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

beforeEach(() => useAuthStore.getState().auth.reset())
afterEach(() => useAuthStore.getState().auth.reset())

test.each([ROLE.USER, ROLE.ADMIN])(
  'role %s sees dispatch status and IDs without current or historical names',
  async (role) => {
    useAuthStore.getState().auth.setUser({ id: 2, username: 'viewer', role })
    render(<DispatchInfoCell channelId={1} raw={raw} />)
    expect(screen.getByText('noahgrape/azure #123:ok $1.5')).toBeVisible()
    expect(document.body).not.toHaveTextContent(name)
    expect(screen.queryByTitle(new RegExp(name))).not.toBeInTheDocument()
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
