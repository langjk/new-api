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

import type {
  DispatchRemoteChannelDetail,
  UpdateDispatchRemoteChannelPayload,
} from '../api'

const INTEGER_PATTERN = /^-?\d+$/
const NON_NEGATIVE_INTEGER_PATTERN = /^\d+$/

export const REMOTE_CHANNEL_PRIORITY_MIN = -999999
export const REMOTE_CHANNEL_PRIORITY_MAX = 999999
export const REMOTE_CHANNEL_WEIGHT_MAX = 1000000

export const remoteChannelBasicSchema = z.object({
  name: z
    .string()
    .trim()
    .min(1, 'Channel name is required')
    .max(191, 'Channel name must be at most 191 characters'),
  status: z.union([z.literal(1), z.literal(2), z.literal(3)]),
  priority: z
    .string()
    .trim()
    .refine(
      (val) => {
        if (!INTEGER_PATTERN.test(val)) return false
        const num = Number(val)
        return (
          Number.isSafeInteger(num) &&
          num >= REMOTE_CHANNEL_PRIORITY_MIN &&
          num <= REMOTE_CHANNEL_PRIORITY_MAX
        )
      },
      { message: 'Enter an integer between -999999 and 999999' }
    ),
  weight: z
    .string()
    .trim()
    .refine(
      (val) => {
        if (!NON_NEGATIVE_INTEGER_PATTERN.test(val)) return false
        const num = Number(val)
        return (
          Number.isSafeInteger(num) &&
          num >= 0 &&
          num <= REMOTE_CHANNEL_WEIGHT_MAX
        )
      },
      { message: 'Enter an integer between 0 and 1000000' }
    ),
  auto_ban: z.boolean(),
})

export type RemoteChannelBasicFormValues = z.infer<
  typeof remoteChannelBasicSchema
>

export function toRemoteChannelFormValues(
  detail: DispatchRemoteChannelDetail
): RemoteChannelBasicFormValues {
  let status: 1 | 2 | 3 = 1
  if (detail.status === 2) {
    status = 2
  } else if (detail.status === 3) {
    status = 3
  }
  return {
    name: detail.name ?? '',
    status,
    priority: String(detail.priority ?? 0),
    weight: String(detail.weight ?? 0),
    auto_ban: detail.auto_ban !== 0,
  }
}

export function buildRemoteChannelUpdatePayload(
  before: DispatchRemoteChannelDetail,
  values: RemoteChannelBasicFormValues
): UpdateDispatchRemoteChannelPayload {
  const payload: UpdateDispatchRemoteChannelPayload = {}
  const trimmedName = values.name.trim()
  if (trimmedName !== before.name) {
    payload.name = trimmedName
  }
  if (
    (values.status === 1 || values.status === 2) &&
    values.status !== before.status
  ) {
    payload.status = values.status
  }
  const nextPriority = Number(values.priority.trim())
  if (nextPriority !== before.priority) {
    payload.priority = nextPriority
  }
  const nextWeight = Number(values.weight.trim())
  if (nextWeight !== before.weight) {
    payload.weight = nextWeight
  }
  const nextAutoBan = values.auto_ban ? 1 : 0
  if (nextAutoBan !== (before.auto_ban !== 0 ? 1 : 0)) {
    payload.auto_ban = nextAutoBan
  }
  return payload
}
