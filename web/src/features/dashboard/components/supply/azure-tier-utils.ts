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
import type { TFunction } from 'i18next'

import { formatNumber } from '@/lib/format'

export type AzureTierFilterValue = '1' | '2' | '3' | '4' | '5' | '6' | 'ptu'
export type OpenAITierFilterValue = '1' | '2' | '3' | '4' | '5'

export function getAzureTierBadgeVariant(
  tier: string
): 'info' | 'neutral' | 'success' {
  if (tier === 'PTU') return 'info'
  if (tier === 'unprobed') return 'neutral'
  return 'success'
}

export function getAzureTierDisplayLabel(tier: string, t: TFunction): string {
  if (tier === 'unprobed') return t('Unprobed')
  return tier
}

export function getAzureTierFilterValue(
  tier: string
): AzureTierFilterValue | null {
  if (tier === 'PTU') return 'ptu'
  if (tier === 'T1') return '1'
  if (tier === 'T2') return '2'
  if (tier === 'T3') return '3'
  if (tier === 'T4') return '4'
  if (tier === 'T5') return '5'
  if (tier === 'T6') return '6'
  return null
}

export function getOpenAITierFilterValue(
  tier: string
): OpenAITierFilterValue | null {
  if (tier === 'T1') return '1'
  if (tier === 'T2') return '2'
  if (tier === 'T3') return '3'
  if (tier === 'T4') return '4'
  if (tier === 'T5') return '5'
  return null
}

export function formatPercent(part: number, total: number): number {
  if (total <= 0) return 0
  return Math.round((part / total) * 100)
}

export function formatYesterdayDelta(
  todayCount: number,
  yesterdayCount: number,
  locale: string | undefined,
  t: TFunction
): string {
  const diff = todayCount - yesterdayCount
  if (diff > 0) {
    return t('+{{count}} vs yesterday ({{yesterday}})', {
      count: formatNumber(diff, locale),
      yesterday: formatNumber(yesterdayCount, locale),
    })
  }
  if (diff < 0) {
    return t('{{count}} vs yesterday ({{yesterday}})', {
      count: formatNumber(diff, locale),
      yesterday: formatNumber(yesterdayCount, locale),
    })
  }
  return t('Same as yesterday ({{yesterday}})', {
    yesterday: formatNumber(yesterdayCount, locale),
  })
}
