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
import { formatBillingCurrencyFromUSD } from '@/lib/currency'

export function formatOverviewMoney(
  quota: number,
  quotaPerUnit: number,
  locale: string | undefined
): string {
  const unit = quotaPerUnit > 0 ? quotaPerUnit : 500000
  return formatBillingCurrencyFromUSD(quota / unit, {
    locale,
    abbreviate: false,
    digitsLarge: 2,
    digitsSmall: 4,
  })
}

export function formatOverviewTimestamp(
  timestamp: number,
  locale: string | undefined
): string {
  if (!timestamp) return '—'
  return new Date(timestamp * 1000).toLocaleString(locale, {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
  })
}

export function getRecentStatusKey(recentStatus: string): string {
  if (recentStatus === 'awaiting_baseline') return 'Awaiting next sample'
  if (recentStatus === 'counter_changed') {
    return 'Counter changed; rebuilding baseline'
  }
  if (recentStatus === 'sampling_gap') {
    return 'Sampling interval exceeded; rebuilding baseline'
  }
  return 'Unavailable or stale'
}
