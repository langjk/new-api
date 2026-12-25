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
import { describe, expect, test } from 'vitest'

import { CHANNEL_STATUS } from '../../constants'
import {
  formatChannelSurvivalDuration,
  getChannelSurvivalInfo,
} from '../channel-survival'

function englishTranslate(
  key: string,
  options?: Record<string, number>
): string {
  if (!options) {
    return key
  }
  return key.replaceAll(/\{\{(\w+)\}\}/g, (_, name: string) =>
    String(options[name] ?? '')
  )
}

describe('getChannelSurvivalInfo', () => {
  test('computes live survival duration for enabled channels from created_time to now', () => {
    const createdTime = 1_700_000_000
    const nowMs = (createdTime + 18 * 3600 + 36 * 60 + 25) * 1000

    const result = getChannelSurvivalInfo(
      {
        created_time: createdTime,
        status: CHANNEL_STATUS.ENABLED,
        other_info: '',
      },
      nowMs
    )

    expect(result).toEqual({
      durationSeconds: 18 * 3600 + 36 * 60 + 25,
      isAlive: true,
      disabledAt: null,
    })
  })

  test('clamps enabled channel survival duration to zero when client clock is behind created_time', () => {
    const createdTime = 1_700_000_100
    const nowMs = (createdTime - 30) * 1000

    const result = getChannelSurvivalInfo(
      {
        created_time: createdTime,
        status: CHANNEL_STATUS.ENABLED,
        other_info: '',
      },
      nowMs
    )

    expect(result).toEqual({
      durationSeconds: 0,
      isAlive: true,
      disabledAt: null,
    })
  })

  test('freezes survival duration at other_info.status_time for manually and automatically disabled channels', () => {
    const createdTime = 1_700_000_000
    const disabledAt = createdTime + 2 * 86400 + 5 * 3600
    const nowMs = (createdTime + 30 * 86400) * 1000

    for (const status of [
      CHANNEL_STATUS.MANUAL_DISABLED,
      CHANNEL_STATUS.AUTO_DISABLED,
    ]) {
      const result = getChannelSurvivalInfo(
        {
          created_time: createdTime,
          status,
          other_info: JSON.stringify({ status_time: disabledAt }),
        },
        nowMs
      )

      expect(result).toEqual({
        durationSeconds: 2 * 86400 + 5 * 3600,
        isAlive: false,
        disabledAt,
      })
    }
  })

  test('returns zero duration when a disabled channel was disabled within the same second it was created', () => {
    const createdTime = 1_700_000_000

    const result = getChannelSurvivalInfo({
      created_time: createdTime,
      status: CHANNEL_STATUS.AUTO_DISABLED,
      other_info: JSON.stringify({ status_time: createdTime }),
    })

    expect(result).toEqual({
      durationSeconds: 0,
      isAlive: false,
      disabledAt: createdTime,
    })
  })

  test('returns null for disabled channels missing a valid status_time or with status_time before created_time', () => {
    const createdTime = 1_700_000_000

    expect(
      getChannelSurvivalInfo({
        created_time: createdTime,
        status: CHANNEL_STATUS.AUTO_DISABLED,
        other_info: '',
      })
    ).toBeNull()

    expect(
      getChannelSurvivalInfo({
        created_time: createdTime,
        status: CHANNEL_STATUS.MANUAL_DISABLED,
        other_info: '{invalid-json',
      })
    ).toBeNull()

    expect(
      getChannelSurvivalInfo({
        created_time: createdTime,
        status: CHANNEL_STATUS.AUTO_DISABLED,
        other_info: JSON.stringify({ status_reason: 'quota' }),
      })
    ).toBeNull()

    expect(
      getChannelSurvivalInfo({
        created_time: createdTime,
        status: CHANNEL_STATUS.AUTO_DISABLED,
        other_info: JSON.stringify({ status_time: createdTime - 1 }),
      })
    ).toBeNull()
  })

  test('returns null when created_time is zero or negative', () => {
    expect(
      getChannelSurvivalInfo({
        created_time: 0,
        status: CHANNEL_STATUS.ENABLED,
        other_info: '',
      })
    ).toBeNull()

    expect(
      getChannelSurvivalInfo({
        created_time: -10,
        status: CHANNEL_STATUS.ENABLED,
        other_info: '',
      })
    ).toBeNull()
  })
})

describe('formatChannelSurvivalDuration', () => {
  test.each([
    [0, '<1m'],
    [59, '<1m'],
    [60, '1m'],
    [3599, '59m'],
    [3600, '1h'],
    [3660, '1h 1m'],
    [18 * 3600 + 36 * 60, '18h 36m'],
    [86399, '23h 59m'],
    [86400, '1d'],
    [86460, '1d'],
    [2 * 86400 + 5 * 3600 + 42 * 60, '2d 5h'],
  ])('formats %i seconds as %s', (seconds, expected) => {
    expect(formatChannelSurvivalDuration(seconds, englishTranslate)).toBe(
      expected
    )
  })

  test('returns empty string for negative or non-finite values', () => {
    expect(formatChannelSurvivalDuration(-1, englishTranslate)).toBe('')
    expect(formatChannelSurvivalDuration(Number.NaN, englishTranslate)).toBe('')
  })
})
