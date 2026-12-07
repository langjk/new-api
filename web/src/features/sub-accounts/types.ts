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
export type { SubAccountManageAction } from '@/features/auth/secure-verification'

/** A login account a top-level supplier opened for one of its own suppliers. */
export interface SubAccount {
  id: number
  username: string
  display_name: string
  remark: string
  status: number
  created_at: number
  /** Unix seconds; 0 when the sub-account never signed in. */
  last_login_at: number
  /** True until the sub-account replaces its system-generated password. */
  must_change_password: boolean
  /** Channels the sub-account uploaded and still owns. */
  channel_count: number
}

export interface SubAccountList {
  items: SubAccount[]
  /** Most sub-accounts one supplier may open, set by the root admin. */
  limit: number
}

export interface SubAccountProfile {
  display_name: string
  remark: string
}

export interface SubAccountInput extends SubAccountProfile {
  username: string
}

/** A system-generated password, returned once when created or reset. */
export interface SubAccountCredential {
  username: string
  password: string
}
