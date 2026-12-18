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
import { useQuery } from '@tanstack/react-query'
import {
  CalendarCheck,
  ChevronLeft,
  ChevronRight,
  Coins,
  RefreshCw,
  TrendingUp,
  BarChart3,
} from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import {
  NativeSelect,
  NativeSelectOption,
} from '@/components/ui/native-select'
import { toIntlLocale } from '@/i18n/languages'
import { formatBillingCurrencyFromUSD } from '@/lib/currency'
import { createServerError } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'

import {
  getDailyStatements,
  type DailyStatementDay,
  type DailyStatementUserOption,
} from '../../api'
import { StatCard } from '../ui/stat-card'
import { StatementDayDetail } from './statement-day-detail'

function getCurrentShanghaiMonth(): string {
  const shanghaiMs = Date.now() + 8 * 3600 * 1000
  const d = new Date(shanghaiMs)
  const year = d.getUTCFullYear()
  const month = String(d.getUTCMonth() + 1).padStart(2, '0')
  return `${year}-${month}`
}

function shiftMonth(monthStr: string, delta: number): string {
  const [yStr, mStr] = monthStr.split('-')
  const year = Number(yStr)
  const monthIndex = Number(mStr) - 1
  const shifted = new Date(Date.UTC(year, monthIndex + delta, 1))
  return `${shifted.getUTCFullYear()}-${String(shifted.getUTCMonth() + 1).padStart(2, '0')}`
}

function formatMonthTitle(monthStr: string, locale: string): string {
  const [yStr, mStr] = monthStr.split('-')
  const date = new Date(Date.UTC(Number(yStr), Number(mStr) - 1, 15))
  return new Intl.DateTimeFormat(locale, {
    year: 'numeric',
    month: 'long',
    timeZone: 'UTC',
  }).format(date)
}

function getWeekdayLabels(locale: string): string[] {
  const fmt = new Intl.DateTimeFormat(locale, {
    weekday: 'short',
    timeZone: 'UTC',
  })
  // 2024-01-01 is a Monday.
  return Array.from({ length: 7 }, (_, i) =>
    fmt.format(new Date(Date.UTC(2024, 0, 1 + i)))
  )
}

function getMondayOffset(dateStr: string): number {
  const [yStr, mStr, dStr] = dateStr.split('-')
  const utcDay = new Date(
    Date.UTC(Number(yStr), Number(mStr) - 1, Number(dStr))
  ).getUTCDay()
  // Convert Sunday=0..Saturday=6 to Monday=0..Sunday=6.
  return (utcDay + 6) % 7
}

function formatUserOptionLabel(
  user: DailyStatementUserOption,
  moneyCompact: (quota: number) => string
): string {
  const base = user.display_name || user.username || `ID ${user.user_id}`
  const parent = user.parent_username ? ` · ${user.parent_username}` : ''
  const amount = user.month_quota > 0 ? ` (${moneyCompact(user.month_quota)})` : ''
  return `${base} · ID ${user.user_id}${parent}${amount}`
}

function getCellHeatClass(quota: number, peakQuota: number): string {
  if (quota <= 0 || peakQuota <= 0) return ''
  const ratio = quota / peakQuota
  if (ratio >= 0.75) return 'bg-primary/15 dark:bg-primary/25'
  if (ratio >= 0.4) return 'bg-primary/10 dark:bg-primary/18'
  if (ratio >= 0.15) return 'bg-primary/5 dark:bg-primary/12'
  return 'bg-muted/40'
}

export function DailyStatementsDashboard() {
  const { t, i18n } = useTranslation()
  const currentMonth = useMemo(() => getCurrentShanghaiMonth(), [])
  const [month, setMonth] = useState(currentMonth)
  const [selectedUserId, setSelectedUserId] = useState<number>(0)
  const [selectedDate, setSelectedDate] = useState<string>('')

  const query = useQuery({
    queryKey: ['daily-statements', month, selectedUserId],
    queryFn: async ({ signal }) => {
      const response = await getDailyStatements(
        {
          month,
          user_id: selectedUserId > 0 ? selectedUserId : undefined,
        },
        signal
      )
      if (!response.success || !response.data) {
        throw createServerError(
          response,
          t('Daily statements are not available yet')
        )
      }
      return response
    },
    refetchInterval: 60_000,
    staleTime: 30_000,
    meta: { errorToast: false },
  })

  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const weekdays = useMemo(() => getWeekdayLabels(locale), [locale])

  if (query.isPending) return <LoadingState />
  if (query.isError || !query.data.data) {
    return (
      <ErrorState
        title={t('Daily statements are not available yet')}
        onRetry={() => {
          void query.refetch()
        }}
      />
    )
  }

  const data = query.data.data
  const quotaPerUnit = query.data.quota_per_unit || 500_000

  const moneyFull = (quota: number) =>
    formatBillingCurrencyFromUSD(quota / quotaPerUnit, {
      locale,
      abbreviate: false,
      digitsLarge: 6,
      digitsSmall: 6,
    })

  const moneyCell = (quota: number) =>
    formatBillingCurrencyFromUSD(quota / quotaPerUnit, {
      locale,
      abbreviate: false,
      digitsLarge: 2,
      digitsSmall: 4,
    })

  // Resolve active selected day within the loaded month.
  const activeDay: DailyStatementDay | undefined = (() => {
    const exact = data.days.find((d) => d.date === selectedDate)
    if (exact) return exact
    const latestSettledWithUsage = [...data.days]
      .reverse()
      .find((d) => d.status === 'settled' && d.quota > 0)
    if (latestSettledWithUsage) return latestSettledWithUsage
    const todayItem = data.days.find((d) => d.date === data.today)
    if (todayItem) return todayItem
    return data.days[0]
  })()

  const leadingBlanks =
    data.days.length > 0 ? getMondayOffset(data.days[0].date) : 0
  const trailingBlanks =
    (7 - ((leadingBlanks + data.days.length) % 7)) % 7
  const canGoNext = month < currentMonth
  const showAccountFilter = data.all_users || data.users.length > 1

  const settledDaysLabel = t('{{count}} settled days', {
    count: data.summary.settled_days,
  })
  const peakDescription = data.summary.peak_date
    ? data.summary.peak_date
    : t('No consumption in this month')

  return (
    <div className='min-w-0 space-y-4'>
      <p className='text-muted-foreground text-sm'>
        {t(
          'Daily statements settle automatically at 00:05 Beijing time (UTC+8) for the previous calendar day and are stored permanently. Today shows live synchronized progress.'
        )}
      </p>

      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='flex flex-wrap items-center gap-1.5'>
          <Button
            type='button'
            variant='outline'
            size='icon'
            aria-label={t('Previous month')}
            onClick={() => {
              setMonth((prev) => shiftMonth(prev, -1))
              setSelectedDate('')
            }}
          >
            <ChevronLeft className='h-4 w-4' />
          </Button>
          <span className='min-w-[140px] text-center text-sm font-semibold'>
            {formatMonthTitle(month, locale)}
          </span>
          <Button
            type='button'
            variant='outline'
            size='icon'
            aria-label={t('Next month')}
            disabled={!canGoNext}
            onClick={() => {
              setMonth((prev) => shiftMonth(prev, 1))
              setSelectedDate('')
            }}
          >
            <ChevronRight className='h-4 w-4' />
          </Button>
          {month !== currentMonth && (
            <Button
              type='button'
              variant='outline'
              size='sm'
              onClick={() => {
                setMonth(currentMonth)
                setSelectedDate('')
              }}
            >
              {t('This month')}
            </Button>
          )}
        </div>

        <div className='flex flex-wrap items-center gap-2'>
          {showAccountFilter && (
            <NativeSelect
              aria-label={t('Filter by account')}
              value={selectedUserId > 0 ? String(selectedUserId) : ''}
              onChange={(event) => {
                const raw = event.target.value
                setSelectedUserId(raw ? Number(raw) : 0)
              }}
              className='w-full min-w-[220px] sm:w-auto sm:max-w-xs'
            >
              <NativeSelectOption value=''>
                {data.all_users ? t('All accounts') : t('All visible accounts')}
              </NativeSelectOption>
              {data.users.map((u) => (
                <NativeSelectOption key={u.user_id} value={String(u.user_id)}>
                  {formatUserOptionLabel(u, moneyCell)}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          )}
          <Button
            type='button'
            variant='ghost'
            size='sm'
            disabled={query.isFetching}
            onClick={() => {
              void query.refetch()
            }}
          >
            <RefreshCw
              className={cn(
                'mr-1.5 h-3.5 w-3.5',
                query.isFetching && 'animate-spin'
              )}
            />
            {t('Refresh')}
          </Button>
        </div>
      </div>

      <div className='grid gap-3 sm:grid-cols-2 xl:grid-cols-4'>
        <StatCard
          title={t('Monthly total')}
          icon={Coins}
          value={moneyFull(data.summary.month_quota)}
          description={t('Includes settled days and live today')}
        />
        <StatCard
          title={t('Settled total')}
          icon={CalendarCheck}
          tone='accent-2'
          value={moneyFull(data.summary.settled_quota)}
          description={settledDaysLabel}
        />
        <StatCard
          title={t('Daily average')}
          icon={BarChart3}
          tone='accent-3'
          value={moneyFull(data.summary.average_daily_quota)}
          description={t('{{count}} active days', {
            count: data.summary.active_days,
          })}
        />
        <StatCard
          title={t('Peak day')}
          icon={TrendingUp}
          value={
            data.summary.peak_quota > 0
              ? moneyFull(data.summary.peak_quota)
              : '—'
          }
          description={peakDescription}
        />
      </div>

      <Card>
        <CardHeader className='flex flex-row flex-wrap items-center justify-between gap-2 pb-3'>
          <CardTitle className='text-base'>
            {t('Daily consumption calendar')}
          </CardTitle>
          <div className='text-muted-foreground flex flex-wrap items-center gap-3 text-xs'>
            <span className='inline-flex items-center gap-1.5'>
              <span className='h-2 w-2 rounded-full bg-emerald-500' />
              {t('Settled')}
            </span>
            <span className='inline-flex items-center gap-1.5'>
              <span className='h-2 w-2 rounded-full bg-amber-500' />
              {t('In progress')}
            </span>
            <span className='inline-flex items-center gap-1.5'>
              <span className='bg-muted-foreground/30 h-2 w-2 rounded-full' />
              {t('No data')}
            </span>
          </div>
        </CardHeader>

        <CardContent className='overflow-x-auto'>
          <div className='min-w-[640px]'>
            <div className='mb-1.5 grid grid-cols-7 gap-1.5'>
              {weekdays.map((dayName) => (
                <div
                  key={dayName}
                  className='text-muted-foreground py-1 text-center text-xs font-medium'
                >
                  {dayName}
                </div>
              ))}
            </div>

            <div className='grid grid-cols-7 gap-1.5'>
              {Array.from({ length: leadingBlanks }, (_, idx) => (
                <div
                  key={`lead-${idx}`}
                  className='bg-muted/20 min-h-[84px] rounded-lg border border-transparent'
                />
              ))}

              {data.days.map((day) => {
                const dayNumber = Number(day.date.slice(-2))
                const isSelected = activeDay?.date === day.date
                const isToday = day.date === data.today
                const isFuture = day.status === 'future'
                const barWidth =
                  data.summary.peak_quota > 0 && day.quota > 0
                    ? Math.max(
                        6,
                        Math.min(
                          100,
                          Math.round(
                            (day.quota / data.summary.peak_quota) * 100
                          )
                        )
                      )
                    : 0

                let dotClass = 'bg-muted-foreground/30'
                if (day.status === 'settled') {
                  dotClass = 'bg-emerald-500'
                } else if (day.status === 'live' || day.status === 'pending') {
                  dotClass = 'bg-amber-500'
                }

                return (
                  <button
                    key={day.date}
                    type='button'
                    disabled={isFuture}
                    onClick={() => setSelectedDate(day.date)}
                    aria-pressed={isSelected}
                    aria-label={`${day.date} ${moneyFull(day.quota)}`}
                    className={cn(
                      'group relative flex min-h-[84px] flex-col justify-between rounded-lg border p-2 text-left transition-all',
                      'focus-visible:ring-ring focus-visible:ring-2 focus-visible:outline-none',
                      isFuture
                        ? 'bg-muted/15 text-muted-foreground/50 cursor-default border-dashed'
                        : 'hover:border-primary/60 cursor-pointer',
                      !isFuture &&
                        getCellHeatClass(day.quota, data.summary.peak_quota),
                      isToday && 'border-primary/50',
                      isSelected &&
                        'border-primary ring-primary/30 ring-2 shadow-xs'
                    )}
                  >
                    <div className='flex items-center justify-between gap-1'>
                      <span
                        className={cn(
                          'text-xs font-semibold tabular-nums',
                          isToday && 'text-primary'
                        )}
                      >
                        {dayNumber}
                      </span>
                      <div className='flex items-center gap-1'>
                        {isToday && (
                          <Badge
                            variant='warning'
                            className='h-4 px-1.5 text-[10px]'
                          >
                            {t('Today')}
                          </Badge>
                        )}
                        {!isFuture && (
                          <span
                            className={cn('h-1.5 w-1.5 rounded-full', dotClass)}
                          />
                        )}
                      </div>
                    </div>

                    <div className='space-y-1'>
                      <p
                        className={cn(
                          'truncate font-mono text-xs font-medium tabular-nums sm:text-[13px]',
                          day.quota > 0
                            ? 'text-foreground'
                            : 'text-muted-foreground/60'
                        )}
                      >
                        {isFuture ? '—' : moneyCell(day.quota)}
                      </p>
                      <div className='bg-muted/60 h-1 w-full overflow-hidden rounded-full'>
                        {barWidth > 0 && (
                          <div
                            className={cn(
                              'h-full rounded-full transition-all',
                              day.status === 'live'
                                ? 'bg-amber-500'
                                : 'bg-primary'
                            )}
                            style={{ width: `${barWidth}%` }}
                          />
                        )}
                      </div>
                    </div>
                  </button>
                )
              })}

              {Array.from({ length: trailingBlanks }, (_, idx) => (
                <div
                  key={`trail-${idx}`}
                  className='bg-muted/20 min-h-[84px] rounded-lg border border-transparent'
                />
              ))}
            </div>
          </div>
        </CardContent>
      </Card>

      {activeDay && (
        <StatementDayDetail
          day={activeDay}
          locale={locale}
          money={moneyFull}
        />
      )}
    </div>
  )
}
