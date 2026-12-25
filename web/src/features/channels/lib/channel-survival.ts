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
import { CHANNEL_STATUS } from '../constants'
import type { Channel } from '../types'

const MINUTE_SECONDS = 60
const HOUR_SECONDS = 60 * MINUTE_SECONDS
const DAY_SECONDS = 24 * HOUR_SECONDS

export interface ChannelSurvivalInfo {
  durationSeconds: number
  isAlive: boolean
  disabledAt: number | null
}

type ChannelSurvivalSource = Pick<
  Channel,
  'created_time' | 'status' | 'other_info'
>

type SurvivalDurationTranslate = (
  key: string,
  options?: Record<string, number>
) => string

function parseChannelStatusTime(
  otherInfo: string | null | undefined
): number | null {
  if (!otherInfo) {
    return null
  }
  try {
    const parsed: unknown = JSON.parse(otherInfo)
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      return null
    }
    const raw = (parsed as Record<string, unknown>).status_time
    let value = Number.NaN
    if (typeof raw === 'number') {
      value = raw
    } else if (typeof raw === 'string' && raw.trim() !== '') {
      value = Number(raw)
    }
    if (!Number.isFinite(value) || value <= 0) {
      return null
    }
    return Math.floor(value)
  } catch {
    return null
  }
}

/**
 * Compute channel survival duration in seconds.
 * - Enabled channels count from `created_time` up to `nowMs`.
 * - Disabled channels freeze at `other_info.status_time - created_time`,
 *   returning `null` when no valid disable timestamp is available.
 */
export function getChannelSurvivalInfo(
  channel: ChannelSurvivalSource,
  nowMs: number = Date.now()
): ChannelSurvivalInfo | null {
  const createdTime = channel.created_time
  if (!Number.isFinite(createdTime) || createdTime <= 0) {
    return null
  }

  if (channel.status === CHANNEL_STATUS.ENABLED) {
    const nowSeconds = Math.floor(nowMs / 1000)
    return {
      durationSeconds: Math.max(0, nowSeconds - createdTime),
      isAlive: true,
      disabledAt: null,
    }
  }

  const statusTime = parseChannelStatusTime(channel.other_info)
  if (statusTime === null || statusTime < createdTime) {
    return null
  }

  return {
    durationSeconds: statusTime - createdTime,
    isAlive: false,
    disabledAt: statusTime,
  }
}

/**
 * Format survival duration using at most two localized units, e.g.
 * "2d 5h" / "2天5小时", "18h 36m" / "18小时36分", "<1m" / "<1分钟".
 */
export function formatChannelSurvivalDuration(
  durationSeconds: number,
  t: SurvivalDurationTranslate
): string {
  if (!Number.isFinite(durationSeconds) || durationSeconds < 0) {
    return ''
  }

  const total = Math.floor(durationSeconds)
  if (total < MINUTE_SECONDS) {
    return t('<1m')
  }

  const days = Math.floor(total / DAY_SECONDS)
  const hours = Math.floor((total % DAY_SECONDS) / HOUR_SECONDS)
  const minutes = Math.floor((total % HOUR_SECONDS) / MINUTE_SECONDS)

  if (days > 0) {
    if (hours > 0) {
      return t('{{days}}d {{hours}}h', { days, hours })
    }
    return t('{{days}}d', { days })
  }

  if (hours > 0) {
    if (minutes > 0) {
      return t('{{hours}}h {{minutes}}m', { hours, minutes })
    }
    return t('{{hours}}h', { hours })
  }

  return t('{{minutes}}m', { minutes })
}
