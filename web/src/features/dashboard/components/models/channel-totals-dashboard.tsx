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
import { useNavigate } from '@tanstack/react-router'
import { CheckCircle2, Clock3, Coins, Receipt, Wallet } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { toIntlLocale } from '@/i18n/languages'
import { formatBillingCurrencyFromUSD } from '@/lib/currency'
import { createServerError } from '@/lib/server-error-message'
import { formatChartTime, type TimeGranularity } from '@/lib/time'
import { useAuthStore } from '@/stores/auth-store'

import {
  getChannelUsageTotals,
  type AccountSettlementAccountOption,
  type ChannelAccountSourceGroup,
  type ChannelUsageGroup,
  type ChannelUsageTimelinePoint,
  type ChannelUsageTotals,
  type ChannelUsageTotalsQueryParams,
} from '../../api'
import {
  DEFAULT_DASHBOARD_CHART_PREFERENCES,
  EMPTY_DASHBOARD_FILTERS,
} from '../../constants'
import type { DashboardFilters, QuotaDataItem } from '../../types'
import { SettlementFormDialog } from '../settlements/settlement-form-dialog'
import { DashboardGuide, InfoTooltip } from '../ui/dashboard-guide'
import { StatCard } from '../ui/stat-card'
import { AccountSourceBreakdownDialog } from './account-source-breakdown-dialog'
import { ConsumptionDistributionChart } from './consumption-distribution-chart'
import { ModelsFilter } from './models-filter-dialog'
import {
  ChannelCreatedRangeFilter,
  ChannelSourceFilter,
  type ChannelCreatedRangeSelection,
} from './reconciliation-filters'
import { UserDownstreamDialog } from './user-downstream-dialog'

const CHART_RANGE_OPTIONS = [
  { days: 0, labelKey: 'All' },
  { days: 1, labelKey: '1 Day' },
  { days: 7, labelKey: '7 Days' },
  { days: 30, labelKey: '30 Days' },
] as const

type ChartRangeDays = (typeof CHART_RANGE_OPTIONS)[number]['days']

function buildChannelSourceTimeline(
  timeline: ChannelUsageTimelinePoint[],
  dailyTimeline: ChannelUsageTimelinePoint[] | undefined,
  updatedAt: number,
  range: ChannelUsageTotals['range'],
  chartRangeDays: ChartRangeDays
): { items: QuotaDataItem[]; granularity: TimeGranularity } {
  const period = Boolean(range?.active)
  if (period && range?.status === 'unavailable') {
    return { items: [], granularity: 'hour' }
  }

  let granularity: TimeGranularity
  let filtered: ChannelUsageTimelinePoint[]
  let startTs: number
  let endTs: number

  if (period && range) {
    const spanSeconds = Math.max(0, range.requested_end - range.requested_start)
    granularity = spanSeconds <= 2 * 86400 ? 'hour' : 'day'
    filtered = timeline
    if (filtered.length === 0) {
      return { items: [], granularity }
    }
    if (granularity === 'hour') {
      startTs = range.requested_start - (range.requested_start % 3600)
      const lastSec = Math.max(startTs, range.requested_end - 1)
      endTs = lastSec - (lastSec % 3600)
    } else {
      startTs = range.requested_start
      endTs = Math.max(startTs, range.requested_end - 1)
    }
  } else {
    granularity = chartRangeDays === 1 ? 'hour' : 'day'
    const anchorEnd = updatedAt || Math.floor(Date.now() / 1000)
    const endHour = anchorEnd - (anchorEnd % 3600)
    const basePoints =
      chartRangeDays === 0 && dailyTimeline && dailyTimeline.length > 0
        ? dailyTimeline
        : timeline
    let cutoff = 0
    if (chartRangeDays === 1) {
      cutoff = endHour - 23 * 3600
    } else if (chartRangeDays === 7) {
      cutoff = endHour - (7 * 24 - 1) * 3600
    } else if (chartRangeDays === 30) {
      cutoff = endHour - (30 * 24 - 1) * 3600
    }
    filtered =
      cutoff > 0
        ? basePoints.filter((point) => point.created_at >= cutoff)
        : basePoints
    if (filtered.length === 0) {
      return { items: [], granularity }
    }
    if (chartRangeDays === 1) {
      startTs = endHour - 23 * 3600
      endTs = endHour
    } else if (chartRangeDays === 7) {
      startTs = Math.min(filtered[0].created_at, endHour - 6 * 86400)
      endTs = endHour
    } else {
      startTs = filtered[0].created_at
      endTs = endHour
    }
  }

  const items: QuotaDataItem[] = filtered.map((point) => ({
    created_at: point.created_at,
    model_name: point.source,
    quota: point.quota,
  }))
  const existingLabels = new Set(
    items.map((item) => formatChartTime(item.created_at, granularity))
  )
  const anchorSource = filtered[0].source
  const step = granularity === 'hour' ? 3600 : 86400
  for (let ts = startTs; ts <= endTs; ts += step) {
    const label = formatChartTime(ts, granularity)
    if (!existingLabels.has(label)) {
      existingLabels.add(label)
      items.push({ created_at: ts, model_name: anchorSource, quota: 0 })
    }
  }
  const endLabel = formatChartTime(endTs, granularity)
  if (!existingLabels.has(endLabel)) {
    items.push({ created_at: endTs, model_name: anchorSource, quota: 0 })
  }
  return { items, granularity }
}

function UsageTable(props: {
  rows: ChannelUsageGroup[]
  users?: boolean
  canManageSettlements?: boolean
  available: boolean
  money: (quota: number) => string
  onUserClick?: (userId: number) => void
  onSettleClick?: (row: ChannelUsageGroup) => void
  onViewSettlementsClick?: (userId: number) => void
  period?: boolean
  periodAvailable?: boolean
}) {
  const { t } = useTranslation()
  return (
    <StaticDataTable
      data={props.rows}
      getRowKey={(row) => (props.users ? row.user_id : row.source)}
      tableProps={{
        'aria-label': t(
          props.users ? 'Consumption by user' : 'Consumption by channel source'
        ),
      }}
      tableClassName={props.users ? 'min-w-[920px]' : 'min-w-[640px]'}
      emptyContent={<EmptyState title={t('No data available')} />}
      columns={[
        {
          id: 'name',
          header: t(props.users ? 'User' : 'Channel source'),
          cell: (row) => {
            let parentRelation = ''
            if (row.parent_id) {
              parentRelation = row.parent_username
                ? t('Sub-account of {{username}} (ID: {{id}})', {
                    username: row.parent_username,
                    id: row.parent_id,
                  })
                : t('Sub-account of ID {{id}}', { id: row.parent_id })
            }
            return (
              <div className='max-w-xs break-all'>
                <p className='font-medium'>
                  {props.users ? (
                    <Button
                      variant='link'
                      className='h-auto max-w-full justify-start p-0 text-left whitespace-normal'
                      onClick={() => props.onUserClick?.(row.user_id)}
                      aria-label={`${t('View downstream consumption')}: ${row.display_name || row.username || row.user_id}`}
                    >
                      {row.display_name || row.username || t('Unknown')}
                    </Button>
                  ) : (
                    row.source
                  )}
                </p>
                {props.users && (
                  <p className='text-muted-foreground text-xs'>
                    {row.username} · ID {row.user_id}
                    {parentRelation ? ` · ${parentRelation}` : null}
                  </p>
                )}
              </div>
            )
          },
        },
        ...(props.period
          ? [
              {
                id: 'period',
                header: t('Consumption in selected period'),
                className: 'text-right',
                cellClassName: 'text-right whitespace-nowrap tabular-nums',
                cell: (row: ChannelUsageGroup) =>
                  props.periodAvailable
                    ? props.money(row.period_quota ?? 0)
                    : '—',
              },
            ]
          : []),
        {
          id: 'count',
          header: t('Channels'),
          className: 'text-right',
          cellClassName: 'text-right tabular-nums',
          cell: (row) => row.channel_count,
        },
        {
          id: 'quota',
          header: (
            <span className='inline-flex items-center justify-end gap-1'>
              <span>{t('Cumulative consumption')}</span>
              <InfoTooltip
                label={t('Cumulative consumption')}
                content={t(
                  'All-time synchronized channel consumption from account start (never reset by month and retains deleted channels observed by the ledger).'
                )}
              />
            </span>
          ),
          className: 'text-right',
          cellClassName: 'text-right whitespace-nowrap tabular-nums',
          cell: (row) => props.money(row.quota),
        },
        ...(props.users
          ? [
              {
                id: 'settled',
                header: (
                  <span className='inline-flex items-center justify-end gap-1'>
                    <span>{t('Settled balance')}</span>
                    <InfoTooltip
                      label={t('Settled balance')}
                      content={t(
                        'Sum of active manual payout records entered in Settlement records (voided records excluded).'
                      )}
                    />
                  </span>
                ),
                className: 'text-right',
                cellClassName: 'text-right whitespace-nowrap tabular-nums',
                cell: (row: ChannelUsageGroup) => {
                  const settled = row.settled_quota ?? 0
                  const count = row.settlement_count ?? 0
                  return (
                    <div>
                      <p>{props.money(settled)}</p>
                      {count > 0 && (
                        <p className='text-muted-foreground text-xs'>
                          {t('{{count}} records', { count })}
                        </p>
                      )}
                    </div>
                  )
                },
              },
              {
                id: 'unsettled',
                header: (
                  <span className='inline-flex items-center justify-end gap-1'>
                    <span>{t('Unsettled')}</span>
                    <InfoTooltip
                      label={t('Unsettled')}
                      content={t(
                        'Cumulative consumption minus active settled payouts. Negative values mean recorded payouts exceed current synced consumption.'
                      )}
                    />
                  </span>
                ),
                className: 'text-right',
                cellClassName: 'text-right whitespace-nowrap tabular-nums',
                cell: (row: ChannelUsageGroup) => {
                  const settled = row.settled_quota ?? 0
                  const unsettled = row.unsettled_quota ?? row.quota - settled
                  let toneClass = 'text-muted-foreground'
                  if (unsettled > 0) {
                    toneClass = 'font-medium text-amber-600 dark:text-amber-400'
                  } else if (unsettled === 0 && settled > 0) {
                    toneClass = 'text-emerald-600 dark:text-emerald-400'
                  }
                  return (
                    <span className={toneClass}>{props.money(unsettled)}</span>
                  )
                },
              },
            ]
          : []),
        {
          id: 'recent',
          header: (
            <span className='inline-flex items-center justify-end gap-1'>
              <span>{t('New consumption synced in five minutes')}</span>
              <InfoTooltip
                label={t('New consumption synced in five minutes')}
                content={t(
                  'Incremental consumption delta synchronized from downstream sites in the latest 5-minute window.'
                )}
              />
            </span>
          ),
          className: 'text-right',
          cellClassName: 'text-right whitespace-nowrap tabular-nums',
          cell: (row) =>
            props.available ? props.money(row.recent_quota) : '—',
        },
        ...(props.users
          ? [
              {
                id: 'actions',
                header: t('Actions'),
                className: 'text-right',
                cellClassName: 'text-right whitespace-nowrap',
                cell: (row: ChannelUsageGroup) => (
                  <div className='inline-flex items-center justify-end gap-1'>
                    <Button
                      type='button'
                      variant='ghost'
                      size='sm'
                      onClick={() => props.onViewSettlementsClick?.(row.user_id)}
                    >
                      <Receipt className='mr-1 size-3.5' aria-hidden='true' />
                      {t('View records')}
                    </Button>
                    {props.canManageSettlements && (
                      <Button
                        type='button'
                        variant='outline'
                        size='sm'
                        onClick={() => props.onSettleClick?.(row)}
                      >
                        {t('Settle')}
                      </Button>
                    )}
                  </div>
                ),
              },
            ]
          : []),
      ]}
    />
  )
}

function AccountSourceTable(props: {
  rows: ChannelAccountSourceGroup[]
  available: boolean
  showRecent: boolean
  money: (quota: number) => string
  onGroupClick: (group: ChannelAccountSourceGroup) => void
  period?: boolean
  periodAvailable?: boolean
}) {
  const { t } = useTranslation()
  const totalChannels = props.rows.reduce(
    (sum, row) => sum + row.channel_count,
    0
  )
  const totalQuota = props.rows.reduce((sum, row) => sum + row.quota, 0)
  const totalPeriodQuota = props.rows.reduce(
    (sum, row) => sum + row.period_quota,
    0
  )

  return (
    <div className='space-y-2'>
      <StaticDataTable
        data={props.rows}
        getRowKey={(row) => `${row.user_id}:${row.source}`}
        tableProps={{
          'aria-label': t('Account and channel source reconciliation'),
        }}
        tableClassName='min-w-[680px]'
        emptyContent={<EmptyState title={t('No data available')} />}
        columns={[
          {
            id: 'account',
            header: t('Top-level account'),
            cell: (row) => (
              <div className='max-w-xs break-all'>
                <div className='flex flex-wrap items-center gap-1.5'>
                  <Button
                    variant='link'
                    className='h-auto max-w-full justify-start p-0 text-left font-medium whitespace-normal'
                    onClick={() => props.onGroupClick(row)}
                    aria-label={`${t('View sub-account breakdown')}: ${row.display_name || row.username || row.user_id} ${row.source}`}
                  >
                    {row.display_name || row.username || t('Unknown')}
                  </Button>
                  {row.sub_account_count > 0 && (
                    <Badge
                      variant='secondary'
                      className='text-[11px] font-normal'
                    >
                      {t('+{{count}} sub-accounts', {
                        count: row.sub_account_count,
                      })}
                    </Badge>
                  )}
                </div>
                <p className='text-muted-foreground text-xs'>
                  {row.username} · ID {row.user_id}
                </p>
              </div>
            ),
          },
          {
            id: 'source',
            header: t('Channel source'),
            cell: (row) => (
              <Badge variant='outline' className='font-mono text-xs font-normal'>
                {row.source}
              </Badge>
            ),
          },
          {
            id: 'count',
            header: t('Channels'),
            className: 'text-right',
            cellClassName: 'text-right tabular-nums',
            cell: (row) => row.channel_count,
          },
          ...(props.period
            ? [
                {
                  id: 'period',
                  header: t('Consumption in selected period'),
                  className: 'text-right',
                  cellClassName: 'text-right whitespace-nowrap tabular-nums',
                  cell: (row: ChannelAccountSourceGroup) =>
                    props.periodAvailable ? props.money(row.period_quota) : '—',
                },
              ]
            : []),
          {
            id: 'quota',
            header: t('Cumulative consumption'),
            className: 'text-right',
            cellClassName: 'text-right whitespace-nowrap tabular-nums',
            cell: (row) => props.money(row.quota),
          },
          ...(props.showRecent
            ? [
                {
                  id: 'recent',
                  header: t('New consumption synced in five minutes'),
                  className: 'text-right',
                  cellClassName: 'text-right whitespace-nowrap tabular-nums',
                  cell: (row: ChannelAccountSourceGroup) =>
                    props.available ? props.money(row.recent_quota) : '—',
                },
              ]
            : []),
        ]}
      />
      {props.rows.length > 0 && (
        <div className='bg-muted/40 flex flex-wrap items-center justify-between gap-2 rounded-lg border px-3 py-2 text-sm font-medium'>
          <span>
            {t('Filtered subtotal')} ({props.rows.length})
          </span>
          <div className='flex flex-wrap items-center gap-4 tabular-nums'>
            <span>
              {t('Channels')}: {totalChannels}
            </span>
            {props.period && (
              <span>
                {t('Consumption in selected period')}:{' '}
                {props.periodAvailable ? props.money(totalPeriodQuota) : '—'}
              </span>
            )}
            <span>
              {t('Total')}: {props.money(totalQuota)}
            </span>
          </div>
        </div>
      )}
    </div>
  )
}

export function ChannelTotalsDashboard() {
  const { t, i18n } = useTranslation()
  const navigate = useNavigate()
  const viewerId = useAuthStore((s) => s.auth.user?.id)
  const [search, setSearch] = useState('')
  const [sort, setSort] = useState<'quota' | 'recent_quota' | 'unsettled'>(
    'quota'
  )
  const [chartRangeDays, setChartRangeDays] = useState<ChartRangeDays>(0)
  const [filters, setFilters] = useState<DashboardFilters>(
    EMPTY_DASHBOARD_FILTERS
  )
  const [selectedSources, setSelectedSources] = useState<string[]>([])
  const [createdRange, setCreatedRange] =
    useState<ChannelCreatedRangeSelection>({})
  const [selectedUser, setSelectedUser] = useState<number | null>(null)
  const [selectedAccountSource, setSelectedAccountSource] = useState<{
    user_id: number
    source: string
  } | null>(null)
  const [settlingAccount, setSettlingAccount] =
    useState<AccountSettlementAccountOption | null>(null)

  const queryParams = useMemo<ChannelUsageTotalsQueryParams | undefined>(() => {
    const next: ChannelUsageTotalsQueryParams = {}
    const createdActive = Boolean(createdRange.start || createdRange.end)
    if (!createdActive && filters.start_timestamp && filters.end_timestamp) {
      next.start_timestamp = Math.floor(filters.start_timestamp.getTime() / 1000)
      next.end_timestamp = Math.floor(filters.end_timestamp.getTime() / 1000)
    }
    if (selectedSources.length > 0) {
      next.sources = selectedSources.join(',')
    }
    if (createdRange.start) {
      next.channel_created_start = Math.floor(
        createdRange.start.getTime() / 1000
      )
    }
    if (createdRange.end) {
      next.channel_created_end = Math.floor(createdRange.end.getTime() / 1000)
    }
    return Object.keys(next).length > 0 ? next : undefined
  }, [filters, selectedSources, createdRange])

  const query = useQuery({
    queryKey: ['channel-usage-totals', queryParams],
    queryFn: async ({ signal }) => {
      const response = await getChannelUsageTotals(signal, queryParams)
      if (!response.success || !response.data) {
        throw createServerError(
          response,
          t('Downstream statistics are not available yet')
        )
      }
      return response
    },
    refetchInterval: 30_000,
    staleTime: 15_000,
    meta: { errorToast: false },
  })
  const responseData = query.data?.data
  const sourceChartData = useMemo(
    () =>
      responseData
        ? buildChannelSourceTimeline(
            responseData.timeline ?? [],
            responseData.daily_timeline,
            responseData.updated_at,
            responseData.range,
            chartRangeDays
          )
        : { items: [], granularity: 'day' as TimeGranularity },
    [responseData, chartRangeDays]
  )
  if (query.isPending) return <LoadingState />
  if (query.isError || !query.data.data) {
    return (
      <ErrorState
        title={t('Downstream statistics are not available yet')}
        onRetry={() => {
          void query.refetch()
        }}
      />
    )
  }
  const data = query.data.data
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const money = (quota: number) =>
    formatBillingCurrencyFromUSD(quota / query.data.quota_per_unit, {
      locale,
      abbreviate: false,
      digitsLarge: 6,
      digitsSmall: 6,
    })
  const stamp = (value: number) =>
    value ? new Date(value * 1000).toLocaleString(locale) : '—'
  const dateStamp = (value: number) =>
    value ? new Date(value * 1000).toLocaleDateString(locale) : ''
  const now = Date.now() / 1000
  const channelCreatedActive = Boolean(data.channel_created_range?.active)
  const scopeFiltered =
    channelCreatedActive || (data.active_sources?.length ?? 0) > 0
  const available =
    !channelCreatedActive &&
    data.metric === 'channel_sync_delta' &&
    !data.error &&
    !data.recent_error &&
    data.window_end - data.window_start >= 240 &&
    data.window_end - data.window_start <= 360 &&
    now >= data.window_end &&
    now - data.window_end <= 900
  const total = data.sources.reduce((sum, row) => sum + row.quota, 0)
  const recent = data.sources.reduce((sum, row) => sum + row.recent_quota, 0)
  const settledTotal = data.users.reduce(
    (sum, row) => sum + (row.settled_quota ?? 0),
    0
  )
  const unsettledTotal = data.users.reduce(
    (sum, row) =>
      sum + (row.unsettled_quota ?? row.quota - (row.settled_quota ?? 0)),
    0
  )
  const settlementCountTotal = data.users.reduce(
    (sum, row) => sum + (row.settlement_count ?? 0),
    0
  )
  const period = Boolean(data.range?.active) && !channelCreatedActive
  const periodAvailable = period && data.range?.status !== 'unavailable'
  const periodTotal = data.sources.reduce(
    (sum, row) => sum + (row.period_quota ?? 0),
    0
  )
  const selected = data.users.find((row) => row.user_id === selectedUser)
  const selectedAccountSourceGroup = data.account_sources?.find(
    (row) =>
      selectedAccountSource !== null &&
      row.user_id === selectedAccountSource.user_id &&
      row.source === selectedAccountSource.source
  )
  const availableSources =
    data.available_sources ??
    [
      ...new Set([
        ...data.sources.map((row) => row.source).filter(Boolean),
        ...selectedSources,
      ]),
    ].sort((a, b) => a.localeCompare(b))
  const includesSubAccounts =
    !data.all_users &&
    viewerId !== undefined &&
    data.users.some((row) => row.parent_id === viewerId)
  let scopeNote = 'Only channels owned by your account are included.'
  if (data.all_users) {
    scopeNote =
      'Administrators see all channel owners; users see only their own channels.'
  } else if (includesSubAccounts) {
    scopeNote =
      'Channels owned by your account and your sub-accounts are included.'
  }
  let primaryValue = money(total)
  let primaryDescription = data.account_start_at
    ? t('Since {{date}} · Last sync: {{time}}', {
        date: dateStamp(data.account_start_at),
        time: stamp(data.updated_at),
      })
    : `${t('Last sync')}: ${stamp(data.updated_at)}`
  if (period) {
    primaryValue = periodAvailable ? money(periodTotal) : '—'
    primaryDescription = `${t('Actual sampled range')}: ${stamp(data.range?.actual_start ?? 0)} – ${stamp(data.range?.actual_end ?? 0)}`
  } else if (channelCreatedActive) {
    const startText = data.channel_created_range?.start
      ? stamp(data.channel_created_range.start)
      : t('Beginning')
    const endText = data.channel_created_range?.end
      ? stamp(data.channel_created_range.end)
      : t('Now')
    primaryDescription = `${t('Channel created time')}: ${startText} – ${endText}`
  }
  const filtered = (rows: ChannelUsageGroup[], usersTable?: boolean) =>
    rows
      .filter((row) =>
        `${row.source} ${row.username} ${row.display_name} ${row.user_id} ${row.parent_username ?? ''}`
          .toLowerCase()
          .includes(search.trim().toLowerCase())
      )
      .sort((a, b) => {
        if (sort === 'unsettled' && usersTable) {
          const aUnsettled = a.unsettled_quota ?? a.quota - (a.settled_quota ?? 0)
          const bUnsettled = b.unsettled_quota ?? b.quota - (b.settled_quota ?? 0)
          if (aUnsettled !== bUnsettled) return bUnsettled - aUnsettled
        } else if (period && sort === 'quota') {
          const diff = (b.period_quota ?? 0) - (a.period_quota ?? 0)
          if (diff !== 0) return diff
        } else if (sort === 'recent_quota') {
          const diff = b.recent_quota - a.recent_quota
          if (diff !== 0) return diff
        } else {
          const diff = b.quota - a.quota
          if (diff !== 0) return diff
        }
        return a.source.localeCompare(b.source) || a.user_id - b.user_id
      })
  const filteredAccountSources = (rows: ChannelAccountSourceGroup[]) => {
    const needle = search.trim().toLowerCase()
    return rows
      .filter((row) => {
        if (!needle) return true
        const memberText = (row.members ?? [])
          .map((m) => `${m.username} ${m.display_name} ${m.user_id}`)
          .join(' ')
        return `${row.username} ${row.display_name} ${row.user_id} ${row.source} ${memberText}`
          .toLowerCase()
          .includes(needle)
      })
      .sort((a, b) => {
        if (period && sort === 'quota') {
          const diff = b.period_quota - a.period_quota
          if (diff !== 0) return diff
        } else if (sort === 'recent_quota' && !channelCreatedActive) {
          const diff = b.recent_quota - a.recent_quota
          if (diff !== 0) return diff
        } else {
          const diff = b.quota - a.quota
          if (diff !== 0) return diff
        }
        return (
          a.username.localeCompare(b.username) ||
          a.user_id - b.user_id ||
          a.source.localeCompare(b.source)
        )
      })
  }
  const handleResetAllScopes = () => {
    setFilters(EMPTY_DASHBOARD_FILTERS)
    setSelectedSources([])
    setCreatedRange({})
  }
  let status = t('Unavailable or stale')
  if (data.recent_error === 'awaiting_baseline') {
    status = t('Awaiting next sample')
  }
  if (data.recent_error === 'counter_changed') {
    status = t('Counter changed; rebuilding baseline')
  }
  if (data.recent_error === 'sampling_gap') {
    status = t('Sampling interval exceeded; rebuilding baseline')
  }
  return (
    <div className='min-w-0 space-y-4'>
      <DashboardGuide
        summary={t(
          'All-time synchronized channel consumption and settlement reconciliation from account start, without splitting by month.'
        )}
        items={[
          {
            title: t('Cumulative consumption'),
            description: t(
              'Aggregated from the master channel sync ledger since account start. Retains observed usage of deleted channels and never resets monthly.'
            ),
          },
          {
            title: t('Settled & Unsettled'),
            description: t(
              'Unsettled = Cumulative consumption minus active manual payout records in Settlement records. Recording a payout never modifies channel consumption counters.'
            ),
          },
          {
            title: t('Difference from other tabs'),
            description: t(
              'Daily statements lock daily snapshots at 00:05 UTC+8; Downstream analytics aggregates hourly site-level model reports. Short-term differences come from sync latency.'
            ),
          },
        ]}
      />
      <div className='grid gap-3 sm:grid-cols-2 xl:grid-cols-4'>
        <div className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t(
              period ? 'Consumption in selected period' : 'Cumulative consumption'
            )}
            tooltip={t(
              period
                ? 'Sum of synchronized channel usage deltas recorded inside the selected time range.'
                : 'Total synchronized consumption across all visible channels from account start through the latest sync.'
            )}
            icon={Coins}
            value={primaryValue}
            description={primaryDescription}
          />
        </div>
        <div className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t('Settled balance')}
            tooltip={t(
              'Total active payout records logged in Settlement records for visible accounts (voided records excluded).'
            )}
            icon={CheckCircle2}
            tone='accent-2'
            value={money(settledTotal)}
            description={t('{{count}} active records', {
              count: settlementCountTotal,
            })}
          />
        </div>
        <div className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t('Unsettled')}
            tooltip={t(
              'Remaining amount to reconcile: Cumulative consumption minus active settled balance.'
            )}
            icon={Wallet}
            tone='accent-3'
            value={money(unsettledTotal)}
            description={
              unsettledTotal < 0
                ? t('Settled amount exceeds cumulative consumption')
                : t('Cumulative consumption minus active settlements')
            }
          />
        </div>
        <div className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t('New consumption synced in five minutes')}
            tooltip={t(
              'Total consumption delta synced from downstream sites within the most recent 5-minute window, subject to downstream billing delays.'
            )}
            icon={Clock3}
            tone='accent-2'
            value={available ? money(recent) : '—'}
            description={
              available
                ? `${stamp(data.window_start)} – ${stamp(data.window_end)}`
                : status
            }
          />
        </div>
      </div>
      <p role='status' className='text-muted-foreground text-sm'>
        {t(scopeNote)}
      </p>
      {data.error && (
        <p role='alert'>
          {t('Last successful sync')}: {stamp(data.updated_at)}
        </p>
      )}
      <div className='flex flex-wrap items-center gap-2'>
        <ModelsFilter
          preferences={DEFAULT_DASHBOARD_CHART_PREFERENCES}
          currentFilters={filters}
          onFilterChange={(next) => {
            setCreatedRange({})
            setFilters(next)
          }}
          onReset={() => setFilters(EMPTY_DASHBOARD_FILTERS)}
          timeOnly
          maxRangeDays={0}
          titleKey='Consumption time range'
          descriptionKey='Query consumption by synchronization time across all recorded history.'
        />
        <ChannelSourceFilter
          options={availableSources}
          selected={selectedSources}
          onChange={setSelectedSources}
        />
        <ChannelCreatedRangeFilter
          value={createdRange}
          onChange={(next) => {
            if (next.start || next.end) {
              setFilters(EMPTY_DASHBOARD_FILTERS)
            }
            setCreatedRange(next)
          }}
        />
        <Button
          variant='outline'
          aria-pressed={!queryParams}
          onClick={handleResetAllScopes}
        >
          {t('All time')}
        </Button>
        <Input
          aria-label={t('Search sources or users')}
          placeholder={t('Search sources or users')}
          value={search}
          onChange={(event) => setSearch(event.target.value)}
          className='w-full sm:max-w-xs'
        />
        <Button
          variant='outline'
          aria-pressed={sort === 'quota'}
          onClick={() => setSort('quota')}
        >
          {t(
            period
              ? 'Sort by period consumption'
              : 'Sort by cumulative consumption'
          )}
        </Button>
        <Button
          variant='outline'
          aria-pressed={sort === 'recent_quota'}
          onClick={() => setSort('recent_quota')}
        >
          {t('Sort by synced increase')}
        </Button>
        <Button
          variant='outline'
          aria-pressed={sort === 'unsettled'}
          onClick={() => setSort('unsettled')}
        >
          {t('Sort by unsettled')}
        </Button>
        <Button
          variant='ghost'
          disabled={query.isFetching}
          onClick={() => {
            void query.refetch()
          }}
        >
          {t('Refresh')}
        </Button>
      </div>
      {period && (
        <div role='status' className='text-muted-foreground space-y-1 text-sm'>
          <p>
            {t('Requested range')}: {stamp(data.range?.requested_start ?? 0)} –{' '}
            {stamp(data.range?.requested_end ?? 0)}
          </p>
          <p>
            {t('Recorded history')}: {stamp(data.range?.available_from ?? 0)} –{' '}
            {stamp(data.range?.available_until ?? 0)}
          </p>
          <p>
            {t(
              'Period totals use complete samples within the selected range. Boundaries are rounded inward to approximately five-minute samples; missing history is not counted as zero.'
            )}
          </p>
          {data.range?.status === 'partial' && (
            <p role='alert'>
              {t(
                'Partial history: the displayed amount covers only available samples.'
              )}
            </p>
          )}
          {data.range?.status === 'unavailable' && (
            <p role='alert'>
              {t('No recorded samples are available for this period.')}
            </p>
          )}
        </div>
      )}
      {scopeFiltered && (
        <div
          role='status'
          className='bg-muted/40 flex flex-wrap items-center justify-between gap-2 rounded-lg border px-3 py-2 text-sm'
        >
          <div className='text-muted-foreground space-y-0.5'>
            <p className='text-foreground font-medium'>
              {t('Reconciliation scope active')}
            </p>
            <p>
              {channelCreatedActive
                ? t(
                    'Showing live channels created inside the selected window. Original cumulative usage ledger counters are untouched.'
                  )
                : t(
                    'Showing cumulative usage filtered by the selected channel sources. Original usage ledger counters are untouched.'
                  )}
            </p>
          </div>
          <Button
            type='button'
            variant='outline'
            size='sm'
            onClick={handleResetAllScopes}
          >
            {t('Clear reconciliation scope')}
          </Button>
        </div>
      )}
      {!channelCreatedActive && (
        <ConsumptionDistributionChart
          title={`${t('Channel source')} · ${t('Quota Distribution')}`}
          data={sourceChartData.items}
          defaultChartType='bar'
          timeGranularity={sourceChartData.granularity}
          headerActions={
            !period ? (
              <div className='bg-muted/60 inline-flex h-7 w-full overflow-x-auto rounded-lg border p-0.5 sm:h-8 sm:w-auto'>
                {CHART_RANGE_OPTIONS.map((option) => (
                  <button
                    key={option.days}
                    type='button'
                    aria-pressed={chartRangeDays === option.days}
                    onClick={() => setChartRangeDays(option.days)}
                    className={`inline-flex shrink-0 items-center rounded-md px-2.5 text-xs font-medium transition-colors ${
                      chartRangeDays === option.days
                        ? 'bg-background text-foreground shadow-sm'
                        : 'text-muted-foreground hover:text-foreground'
                    }`}
                  >
                    {t(option.labelKey)}
                  </button>
                ))}
              </div>
            ) : null
          }
        />
      )}
      {data.account_sources !== undefined && (
        <section className='space-y-2'>
          <div className='flex flex-wrap items-center justify-between gap-2'>
            <h3 className='font-medium'>
              {t('Account × Channel source (with sub-accounts)')}
            </h3>
            <p className='text-muted-foreground text-xs'>
              {t(
                'Rolls up each top-level account with its sub-accounts per channel source for bill reconciliation.'
              )}
            </p>
          </div>
          <AccountSourceTable
            rows={filteredAccountSources(data.account_sources)}
            available={available}
            showRecent={!channelCreatedActive}
            money={money}
            period={period}
            periodAvailable={periodAvailable}
            onGroupClick={(group) =>
              setSelectedAccountSource({
                user_id: group.user_id,
                source: group.source,
              })
            }
          />
        </section>
      )}
      <section className='space-y-2'>
        <h3 className='font-medium'>{t('Consumption by channel source')}</h3>
        <UsageTable
          rows={filtered(data.sources)}
          available={available}
          money={money}
          period={period}
          periodAvailable={periodAvailable}
        />
      </section>
      <section className='space-y-2'>
        <h3 className='font-medium'>{t('Consumption by user')}</h3>
        <UsageTable
          rows={filtered(data.users, true)}
          users
          canManageSettlements={data.all_users}
          available={available}
          money={money}
          period={period}
          periodAvailable={periodAvailable}
          onUserClick={setSelectedUser}
          onViewSettlementsClick={(userId) => {
            void navigate({
              to: '/dashboard/$section',
              params: { section: 'settlements' },
              search: { user_id: userId },
            })
          }}
          onSettleClick={(row) => {
            const settled = row.settled_quota ?? 0
            setSettlingAccount({
              user_id: row.user_id,
              username: row.username,
              display_name: row.display_name,
              parent_id: row.parent_id,
              parent_username: row.parent_username,
              consumed_quota: row.quota,
              settled_quota: settled,
              unsettled_quota: row.unsettled_quota ?? row.quota - settled,
              settlement_count: row.settlement_count ?? 0,
              last_settled_at: row.last_settled_at,
            })
          }}
        />
      </section>
      <UserDownstreamDialog
        user={selected}
        onClose={() => setSelectedUser(null)}
        money={money}
        recentAvailable={available}
        period={period}
        periodAvailable={periodAvailable}
      />
      <AccountSourceBreakdownDialog
        group={selectedAccountSourceGroup}
        onClose={() => setSelectedAccountSource(null)}
        money={money}
        recentAvailable={available}
        showRecent={!channelCreatedActive}
        period={period}
        periodAvailable={periodAvailable}
      />
      {data.all_users && (
        <SettlementFormDialog
          open={Boolean(settlingAccount)}
          onOpenChange={(open) => {
            if (!open) setSettlingAccount(null)
          }}
          quotaPerUnit={query.data.quota_per_unit || 500000}
          presetAccount={settlingAccount}
          lockAccount
        />
      )}
      <p className='text-muted-foreground text-xs'>
        {t(
          'User consumption belongs to channels they created. Deleted channels observed after this dashboard starts retain their last cumulative amount; earlier deleted history cannot be reconstructed.'
        )}
      </p>
    </div>
  )
}
