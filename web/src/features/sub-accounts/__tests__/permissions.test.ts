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
import { describe, expect, it } from 'vitest'

import { ROLE } from '@/lib/roles'
import type { AuthUser } from '@/stores/auth-store'

import { canManageSubAccounts } from '../lib/permissions'

function supplier(overrides: Partial<AuthUser> = {}): AuthUser {
  return {
    id: 3,
    username: 'supplier',
    role: ROLE.ADMIN,
    parent_id: 0,
    permissions: { admin_permissions: { sub_account: { manage: true } } },
    ...overrides,
  }
}

describe('canManageSubAccounts', () => {
  it('admits a top-level supplier granted the sub-account permission', () => {
    expect(canManageSubAccounts(supplier())).toBe(true)
  })

  it('refuses suppliers without the permission, sub-accounts, root and signed-out visitors', () => {
    expect(
      canManageSubAccounts(supplier({ permissions: { admin_permissions: {} } }))
    ).toBe(false)
    expect(canManageSubAccounts(supplier({ parent_id: 1 }))).toBe(false)
    expect(canManageSubAccounts(supplier({ role: ROLE.SUPER_ADMIN }))).toBe(
      false
    )
    expect(canManageSubAccounts(supplier({ role: ROLE.USER }))).toBe(false)
    expect(canManageSubAccounts(null)).toBe(false)
  })
})
