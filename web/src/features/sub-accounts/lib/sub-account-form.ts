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
import { z } from 'zod'

// Limits mirror the users table validation on the server.
export const SUB_ACCOUNT_USERNAME_MAX = 20
export const SUB_ACCOUNT_DISPLAY_NAME_MAX = 20
export const SUB_ACCOUNT_REMARK_MAX = 255

export const subAccountFormSchema = z.object({
  username: z
    .string()
    .trim()
    .min(1, 'Username is required')
    .max(SUB_ACCOUNT_USERNAME_MAX, 'Username must be at most 20 characters'),
  display_name: z
    .string()
    .trim()
    .max(
      SUB_ACCOUNT_DISPLAY_NAME_MAX,
      'Display name must be at most 20 characters'
    ),
  remark: z
    .string()
    .trim()
    .max(SUB_ACCOUNT_REMARK_MAX, 'Remark must be at most 255 characters'),
})

export type SubAccountFormValues = z.infer<typeof subAccountFormSchema>

export const EMPTY_SUB_ACCOUNT_FORM: SubAccountFormValues = {
  username: '',
  display_name: '',
  remark: '',
}
