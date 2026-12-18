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
  BarChart3,
  Calendar,
  CalendarCheck,
  ChevronLeft,
  ChevronRight,
  Coins,
  List,
  RefreshCw,
  TrendingUp,
} from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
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
  type DailyStatementDayStatus,
  type DailyStatementUserOption,
} from '../../api'
import { DashboardGuide } from '../ui/dashboard-guide'
import { StatCard } from '../ui/stat-card'
import { StatementDayDetail } from './statement-day-detail'

type StatementsViewMode = 'all' | 'month'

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

function formatMonthTitle(
  monthStr: string,
  locale: string | undefined
): string {
  const [yStr, mStr] = monthStr.split('-')
  const date = new Date(Date.UTC(Number(yStr), Number(mStr) - 1, 15))
  return new Intl.DateTimeFormat(locale, {
    year: 'numeric',
    month: 'long',
    timeZone: 'UTC',
  }).format(date)
}

function getWeekdayLabels(locale: string | undefined): string[] {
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
  const quota = user.total_quota ?? user.month_quota
  const amount = quota > 0 ? ` (${moneyCompact(quota)})` : ''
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

function getDayStatusBadge(status: DailyStatementDayStatus): {
  labelKey: string
  variant: 'default' | 'secondary' | 'warning' | 'outline'
} {
  switch (status) {
    case 'settled':
      return { labelKey: 'Statement finalized', variant: 'default' }
    case 'live':
      return { labelKey: 'In progress', variant: 'warning' }
    case 'pending':
      return { labelKey: 'Pending settlement', variant: 'secondary' }
    case 'future':
      return { labelKey: 'Upcoming', variant: 'outline' }
    default:
      return { labelKey: 'No data', variant: 'outline' }
  }
}

export function DailyStatementsDashboard() {
  const { t, i18n } = useTranslation()
  const currentMonth = useMemo(() => getCurrentShanghaiMonth(), [])
  const [viewMode, setViewMode] = useState<StatementsViewMode>('all')
  const [month, setMonth] = useState(currentMonth)
  const [selectedUserId, setSelectedUserId] = useState<number>(0)
  const [selectedDate, setSelectedDate] = useState<string>('')
  const [hideZeroDays, setHideZeroDays] = useState(false)

  const query = useQuery({
    queryKey: [
      'daily-statements',
      viewMode,
      viewMode === 'month' ? month : 'all',
      selectedUserId,
    ],
    queryFn: async ({ signal }) => {
      const response = await getDailyStatements(
        viewMode === 'all'
          ? {
              scope: 'all',
              user_id: selectedUserId > 0 ? selectedUserId : undefined,
            }
          : {
              scope: 'month',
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
  const isAllMode = viewMode === 'all'
  const totalQuota = data.summary.total_quota ?? data.summary.month_quota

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

  // Resolve active selected day within the loaded range.
  const activeDay: DailyStatementDay | undefined = (() => {
    const exact = data.days.find((d) => d.date === selectedDate)
    if (exact) return exact
    const latestSettledWithUsage = [...data.days]
      .reverse()
      .find((d) => d.status === 'settled' && d.quota > 0)
    if (latestSettledWithUsage) return latestSettledWithUsage
    const todayItem = data.days.find((d) => d.date === data.today)
    if (todayItem) return todayItem
    return data.days.at(-1)
  })()

  const reversedAllDays = [...data.days].reverse()
  const visibleAllDays = hideZeroDays
    ? reversedAllDays.filter((d) => d.quota > 0 || d.date === data.today)
    : reversedAllDays

  const leadingBlanks =
    data.days.length > 0 ? getMondayOffset(data.days[0].date) : 0
  const trailingBlanks = (7 - ((leadingBlanks + data.days.length) % 7)) % 7
  const canGoNext = month < currentMonth
  const showAccountFilter = data.all_users || data.users.length > 1

  const periodStart =
    data.period_start || data.account_start_date || data.days[0]?.date || ''
  const periodEnd =
    data.period_end || data.today || data.days.at(-1)?.date || ''
  const settledDaysLabel = t('{{count}} settled days', {
    count: data.summary.settled_days,
  })
  const peakDescription = data.summary.peak_date
    ? data.summary.peak_date
    : t(isAllMode ? 'No consumption recorded' : 'No consumption in this month')

  return (
    <div className='min-w-0 space-y-4'>
      <DashboardGuide
        summary={t(
          'Daily consumption statements finalized at 00:05 Beijing time (UTC+8). By default, all usage is aggregated continuously from account creation without splitting by month.'
        )}
        items={[
          {
            title: t('All usage vs Monthly calendar'),
            description: t(
              'All usage starts from the account creation date through today without month boundaries. Switch to Monthly calendar anytime to browse a specific month grid.'
            ),
          },
          {
            title: t('Statement finalized vs Settled balance'),
            description: t(
              'Statement finalized means the system locked that day’s usage total at 00:05 UTC+8. It is separate from manual payout settlements recorded in Settlement records.'
            ),
          },
          {
            title: t('Today live progress'),
            description: t(
              'Today’s row aggregates real-time synchronized hourly deltas and will lock automatically at 00:05 UTC+8 tomorrow.'
            ),
          },
        ]}
      />

      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='flex flex-wrap items-center gap-2'>
          <div className='bg-muted/60 inline-flex rounded-lg border p-0.5'>
            <Button
              type='button'
              variant={isAllMode ? 'secondary' : 'ghost'}
              size='sm'
              className='h-7 gap-1.5 text-xs'
              aria-pressed={isAllMode}
              onClick={() => {
                setViewMode('all')
                setSelectedDate('')
              }}
            >
              <List className='size-3.5' aria-hidden='true' />
              <span>{t('All usage')}</span>
            </Button>
            <Button
              type='button'
              variant={!isAllMode ? 'secondary' : 'ghost'}
              size='sm'
              className='h-7 gap-1.5 text-xs'
              aria-pressed={!isAllMode}
              onClick={() => {
                setViewMode('month')
                setSelectedDate('')
              }}
            >
              <Calendar className='size-3.5' aria-hidden='true' />
              <span>{t('Monthly calendar')}</span>
            </Button>
          </div>

          {isAllMode && periodStart && periodEnd && (
            <Badge variant='outline' className='font-mono text-xs font-normal'>
              {t('Since account start: {{start}} – {{end}}', {
                start: periodStart,
                end: periodEnd,
              })}
            </Badge>
          )}
          {!isAllMode && (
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
                  {t('Current month')}
                </Button>
              )}
            </div>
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
                setSelectedDate('')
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
        <div className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t(isAllMode ? 'All-time total' : 'Monthly total')}
            tooltip={t(
              isAllMode
                ? 'Sum of all finalized daily statements plus today’s live synchronized usage since account start.'
                : 'Sum of all finalized daily statements plus today’s live usage within the selected calendar month.'
            )}
            icon={Coins}
            value={moneyFull(totalQuota)}
            description={
              isAllMode && periodStart && periodEnd
                ? `${periodStart} – ${periodEnd}`
                : t('Includes settled days and live today')
            }
          />
        </div>
        <div className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t('Settled total')}
            tooltip={t(
              'Total consumption from completed calendar days already locked at 00:05 UTC+8 (excludes today’s live progress and is separate from manual payout settlements).'
            )}
            icon={CalendarCheck}
            tone='accent-2'
            value={moneyFull(data.summary.settled_quota)}
            description={settledDaysLabel}
          />
        </div>
        <div className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t('Daily average')}
            tooltip={t(
              'Total consumption divided by the number of finalized days plus active live days in the current range.'
            )}
            icon={BarChart3}
            tone='accent-3'
            value={moneyFull(data.summary.average_daily_quota)}
            description={t('{{count}} active days', {
              count: data.summary.active_days,
            })}
          />
        </div>
        <div className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t('Peak day')}
            tooltip={t(
              'Highest single-day consumption recorded within the current scope and account filter.'
            )}
            icon={TrendingUp}
            value={
              data.summary.peak_quota > 0
                ? moneyFull(data.summary.peak_quota)
                : '—'
            }
            description={peakDescription}
          />
        </div>
      </div>

      {isAllMode ? (
        <Card>
          <CardHeader className='flex flex-row flex-wrap items-center justify-between gap-2 pb-3'>
            <div className='space-y-0.5'>
              <CardTitle className='text-base'>
                {t('Daily usage history')}
              </CardTitle>
              <p className='text-muted-foreground text-xs'>
                {t(
                  'Continuous daily records from account start, newest first. Click any day to inspect source, downstream, and user breakdowns.'
                )}
              </p>
            </div>
            <div className='flex flex-wrap items-center gap-2'>
              <Button
                type='button'
                variant={hideZeroDays ? 'secondary' : 'outline'}
                size='sm'
                className='h-7 text-xs'
                aria-pressed={hideZeroDays}
                onClick={() => setHideZeroDays((prev) => !prev)}
              >
                {hideZeroDays ? t('Show all days') : t('Active days only')}
              </Button>
            </div>
          </CardHeader>

          <CardContent>
            {visibleAllDays.length === 0 ? (
              <EmptyState title={t('No data available')} />
            ) : (
              <div className='max-h-[420px] space-y-1.5 overflow-y-auto pr-1'>
                {visibleAllDays.map((day) => {
                  const isSelected = activeDay?.date === day.date
                  const isToday = day.date === data.today
                  const badge = getDayStatusBadge(day.status)
                  const barWidth =
                    data.summary.peak_quota > 0 && day.quota > 0
                      ? Math.max(
                          4,
                          Math.min(
                            100,
                            Math.round(
                              (day.quota / data.summary.peak_quota) * 100
                            )
                          )
                        )
                      : 0

                  return (
                    <button
                      key={day.date}
                      type='button'
                      onClick={() => setSelectedDate(day.date)}
                      aria-pressed={isSelected}
                      aria-label={`${day.date} ${moneyFull(day.quota)}`}
                      className={cn(
                        'hover:border-primary/60 focus-visible:ring-ring flex w-full flex-col gap-2 rounded-xl border px-3 py-2.5 text-left transition-all focus-visible:ring-2 focus-visible:outline-none sm:flex-row sm:items-center sm:justify-between',
                        isSelected
                          ? 'border-primary bg-primary/5 ring-primary/25 ring-2'
                          : 'bg-background'
                      )}
                    >
                      <div className='flex min-w-0 flex-wrap items-center gap-2'>
                        <span className='font-mono text-sm font-semibold tabular-nums'>
                          {day.date}
                        </span>
                        {isToday && (
                          <Badge
                            variant='warning'
                            className='h-5 px-1.5 text-[10px]'
                          >
                            {t('Today')}
                          </Badge>
                        )}
                        <Badge variant={badge.variant} className='text-[11px]'>
                          {t(badge.labelKey)}
                        </Badge>
                        {day.sources.slice(0, 3).map((src) => (
                          <Badge
                            key={src.source}
                            variant='outline'
                            className='text-muted-foreground hidden font-normal sm:inline-flex'
                          >
                            {src.source}
                          </Badge>
                        ))}
                        {day.sources.length > 3 && (
                          <span className='text-muted-foreground hidden text-xs sm:inline'>
                            +{day.sources.length - 3}
                          </span>
                        )}
                      </div>

                      <div className='flex shrink-0 items-center gap-3 sm:min-w-[220px] sm:justify-end'>
                        <div className='bg-muted/60 hidden h-1.5 w-24 overflow-hidden rounded-full sm:block'>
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
                        <span
                          className={cn(
                            'font-mono text-sm font-medium tabular-nums',
                            day.quota > 0
                              ? 'text-foreground'
                              : 'text-muted-foreground'
                          )}
                        >
                          {moneyFull(day.quota)}
                        </span>
                      </div>
                    </button>
                  )
                })}
              </div>
            )}
          </CardContent>
        </Card>
      ) : (
        <Card>
          <CardHeader className='flex flex-row flex-wrap items-center justify-between gap-2 pb-3'>
            <CardTitle className='text-base'>
              {t('Daily consumption calendar')}
            </CardTitle>
            <div className='text-muted-foreground flex flex-wrap items-center gap-3 text-xs'>
              <span className='inline-flex items-center gap-1.5'>
                <span className='h-2 w-2 rounded-full bg-emerald-500' />
                {t('Statement finalized')}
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
                  } else if (
                    day.status === 'live' ||
                    day.status === 'pending'
                  ) {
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
                          'border-primary ring-primary/30 shadow-xs ring-2'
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
                              className={cn(
                                'h-1.5 w-1.5 rounded-full',
                                dotClass
                              )}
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
      )}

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
