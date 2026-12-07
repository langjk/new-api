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

import { isSubAccountChannel } from '../channel-utils'

describe('isSubAccountChannel', () => {
  const supplier = { id: 3, role: ROLE.ADMIN }

  it('marks a channel another account uploaded as status-only for a supplier', () => {
    expect(isSubAccountChannel({ creator_id: 8 }, supplier)).toBe(true)
  })

  it('leaves the supplier its own channels and root every channel', () => {
    expect(isSubAccountChannel({ creator_id: 3 }, supplier)).toBe(false)
    expect(
      isSubAccountChannel({ creator_id: 8 }, { id: 1, role: ROLE.SUPER_ADMIN })
    ).toBe(false)
    expect(isSubAccountChannel({ creator_id: undefined }, supplier)).toBe(false)
    expect(isSubAccountChannel({ creator_id: 8 }, null)).toBe(false)
  })
})
