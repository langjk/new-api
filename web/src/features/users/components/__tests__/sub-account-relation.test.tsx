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
import {
  flexRender,
  getCoreRowModel,
  useReactTable,
} from '@tanstack/react-table'
import { cleanup, render, screen } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, expect, it } from 'vitest'

import {
  transformFormDataToPayload,
  transformUserToFormDefaults,
} from '../../lib/user-form'
import type { User } from '../../types'
import { useUsersColumns } from '../users-columns'

const i18n = createInstance()
await i18n.init({
  lng: 'en',
  resources: { en: { translation: {} } },
  initAsync: false,
})

function RoleCells(props: { users: Partial<User>[] }) {
  const columns = useUsersColumns().filter(
    (column) => 'accessorKey' in column && column.accessorKey === 'role'
  )
  const table = useReactTable({
    columns,
    data: props.users.map(
      (user, index) =>
        ({
          id: index + 1,
          username: `user-${index + 1}`,
          display_name: '',
          role: 10,
          status: 1,
          quota: 0,
          used_quota: 0,
          request_count: 0,
          group: 'default',
          ...user,
        }) as User
    ),
    getCoreRowModel: getCoreRowModel(),
  })
  return (
    <table>
      <tbody>
        {table.getRowModel().rows.map((row) => (
          <tr key={row.id}>
            {row.getVisibleCells().map((cell) => (
              <td key={cell.id}>
                {flexRender(cell.column.columnDef.cell, cell.getContext())}
              </td>
            ))}
          </tr>
        ))}
      </tbody>
    </table>
  )
}

function renderRoleCells(users: Partial<User>[]) {
  render(
    <I18nextProvider i18n={i18n}>
      <RoleCells users={users} />
    </I18nextProvider>
  )
  return screen.getAllByRole('cell')
}

afterEach(() => {
  cleanup()
})

it('names the top-level supplier under a sub-account role', () => {
  const [cell] = renderRoleCells([
    { parent_id: 12, parent_username: 'supplier-a' },
  ])

  expect(cell).toHaveTextContent('Admin')
  expect(screen.getByText('Sub-account of supplier-a (ID: 12)')).toBeVisible()
})

it('falls back to the supplier ID when the supplier username is missing', () => {
  renderRoleCells([{ parent_id: 12 }])

  expect(screen.getByText('Sub-account of ID 12')).toBeVisible()
})

it('shows the sub-account count for a supplier and nothing extra for others', () => {
  const [supplier, plain] = renderRoleCells([
    { sub_account_count: 3 },
    { role: 1 },
  ])

  expect(supplier).toHaveTextContent('Sub-accounts: 3')
  expect(plain).toHaveTextContent(/^User$/)
})

it('shows custom sub-account limit alongside count for top-level suppliers', () => {
  const [custom, zero] = renderRoleCells([
    { sub_account_count: 2, max_sub_accounts: 5 },
    { sub_account_count: 0, max_sub_accounts: 0 },
  ])

  expect(custom).toHaveTextContent('Sub-accounts: 2 / 5')
  expect(zero).toHaveTextContent('Sub-accounts: 0 / 0')
})

it('maps max_sub_accounts between user records and form payloads', () => {
  const defaults = transformUserToFormDefaults({
    id: 5,
    username: 'sup',
    display_name: 'Sup',
    role: 10,
    status: 1,
    quota: 0,
    used_quota: 0,
    request_count: 0,
    group: 'default',
    max_sub_accounts: 0,
  })
  expect(defaults.max_sub_accounts).toBe('0')

  const updateWithLimit = transformFormDataToPayload(
    { ...defaults, max_sub_accounts: '25' },
    5,
    undefined,
    0
  )
  expect(updateWithLimit.max_sub_accounts).toBe(25)

  const updateClearLimit = transformFormDataToPayload(
    { ...defaults, max_sub_accounts: '' },
    5,
    undefined,
    0
  )
  expect(updateClearLimit.max_sub_accounts).toBeNull()

  const subAccountUpdate = transformFormDataToPayload(
    { ...defaults, max_sub_accounts: '10' },
    6,
    undefined,
    5
  )
  expect(subAccountUpdate.max_sub_accounts).toBeUndefined()

  const createWithDefault = transformFormDataToPayload(
    { ...defaults, max_sub_accounts: '' },
    undefined,
    undefined,
    0
  )
  expect(createWithDefault.max_sub_accounts).toBeUndefined()
})
