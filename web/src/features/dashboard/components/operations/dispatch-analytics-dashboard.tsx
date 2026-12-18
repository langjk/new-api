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
import { Link } from '@tanstack/react-router'
import {
  Activity,
  CheckCircle2,
  GitBranch,
  RefreshCw,
  RotateCw,
  Send,
} from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { IconBadge } from '@/components/ui/icon-badge'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { createServerError } from '@/lib/server-error-message'
import { formatChartTime } from '@/lib/time'
import { cn } from '@/lib/utils'

import { getHubDispatchAnalytics } from '../../api'
import {
  AnalyticsBarChart,
  type AnalyticsBarPoint,
} from '../ui/analytics-bar-chart'
import { DashboardGuide } from '../ui/dashboard-guide'
import { PanelWrapper } from '../ui/panel-wrapper'
import { StatCard, type StatCardDetail } from '../ui/stat-card'

const DISPATCH_WINDOW_OPTIONS = [
  { days: 1, labelKey: '1 Day' },
  { days: 7, labelKey: '7 Days' },
  { days: 14, labelKey: '14 Days' },
  { days: 30, labelKey: '30 Days' },
] as const

type DispatchWindowDays = (typeof DISPATCH_WINDOW_OPTIONS)[number]['days']

const SYNC_TYPE_LABEL_KEYS: Record<string, string> = {
  usage_sync: 'Usage sync',
  man_usage_sync: 'Supplier usage sync',
  dashboard_sync: 'Dashboard sync',
}

const PUSH_ACTION_LABEL_KEYS: Record<string, string> = {
  create: 'Create delivery',
  update_group: 'Update group',
  repush: 'Repush',
  bind: 'Bind existing',
}

function formatDurationMs(
  ms: number,
  locale: Intl.LocalesArgument
): string {
  if (!ms || ms <= 0) return '—'
  if (ms < 1000) return `${formatNumber(ms, locale)} ms`
  return `${formatNumber(Number((ms / 1000).toFixed(2)), locale)} s`
}

function formatRate(
  success: number,
  denom: number,
  locale: Intl.LocalesArgument
): string {
  if (denom <= 0) return '—'
  const pct = Number(((success / denom) * 100).toFixed(1))
  return `${formatNumber(pct, locale)}%`
}

export function DispatchAnalyticsDashboard() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [days, setDays] = useState<DispatchWindowDays>(7)

  const query = useQuery({
    queryKey: ['dashboard', 'dispatch-analytics', days],
    queryFn: async ({ signal }) => {
      const response = await getHubDispatchAnalytics(days, signal)
      if (!response.success || !response.data) {
        throw createServerError(
          response,
          t('Failed to load dispatch analytics')
        )
      }
      return response.data
    },
    refetchInterval: 60_000,
    staleTime: 30_000,
    meta: { errorToast: false },
  })

  const successLabel = t('Succeeded')
  const retryLabel = t('Retried')
  const failedLabel = t('Failed')
  const partialLabel = t('Partial')

  const pushTrendData = useMemo<AnalyticsBarPoint[]>(() => {
    const data = query.data
    if (!data) return []
    const rows: AnalyticsBarPoint[] = []
    for (const point of data.push_trend) {
      const label = formatChartTime(point.bucket, data.granularity)
      rows.push({ time: label, series: successLabel, value: point.success })
      rows.push({ time: label, series: retryLabel, value: point.retry })
      rows.push({ time: label, series: failedLabel, value: point.failed })
    }
    return rows
  }, [failedLabel, query.data, retryLabel, successLabel])

  const syncTrendData = useMemo<AnalyticsBarPoint[]>(() => {
    const data = query.data
    if (!data) return []
    const rows: AnalyticsBarPoint[] = []
    for (const point of data.sync_trend) {
      const label = formatChartTime(point.bucket, data.granularity)
      rows.push({ time: label, series: successLabel, value: point.success })
      rows.push({ time: label, series: partialLabel, value: point.partial })
      rows.push({ time: label, series: failedLabel, value: point.failed })
    }
    return rows
  }, [failedLabel, partialLabel, query.data, successLabel])

  if (query.isPending) {
    return <LoadingState />
  }

  if (query.isError || !query.data) {
    return (
      <ErrorState
        title={t('Failed to load dispatch analytics')}
        onRetry={() => {
          void query.refetch()
        }}
      />
    )
  }

  const data = query.data
  const summary = data.summary

  const hasPushTrend = data.push_trend.some(
    (p) => p.success > 0 || p.retry > 0 || p.failed > 0
  )
  const hasSyncTrend = data.sync_trend.some(
    (p) => p.success > 0 || p.partial > 0 || p.failed > 0
  )

  const mappingDetails: StatCardDetail[] = [
    {
      label: t('Dispatch failed'),
      value: formatNumber(summary.mapping_failed, locale),
      tone: summary.mapping_failed > 0 ? 'destructive' : 'success',
    },
    {
      label: t('Queued'),
      value: formatNumber(
        summary.mapping_pending + summary.mapping_waiting,
        locale
      ),
      tone:
        summary.mapping_pending + summary.mapping_waiting > 0
          ? 'warning'
          : 'muted',
    },
  ]

  const pushRateValue = summary.has_push_rate
    ? `${formatNumber(summary.push_success_rate, locale)}%`
    : '—'
  let pushFailureTone: StatCardDetail['tone'] = 'muted'
  if (summary.push_failed > 0) {
    pushFailureTone = 'destructive'
  } else if (summary.push_retry > 0) {
    pushFailureTone = 'warning'
  }

  const pushDetails: StatCardDetail[] = [
    {
      label: t('Succeeded'),
      value: formatNumber(summary.push_success, locale),
      tone: 'success',
    },
    {
      label: t('Retried / failed'),
      value: formatNumber(summary.push_retry + summary.push_failed, locale),
      tone: pushFailureTone,
    },
  ]

  const syncRateValue = summary.has_sync_rate
    ? `${formatNumber(summary.sync_success_rate, locale)}%`
    : '—'
  const syncDetails: StatCardDetail[] = [
    {
      label: t('Partial'),
      value: formatNumber(summary.sync_partial, locale),
      tone: summary.sync_partial > 0 ? 'warning' : 'muted',
    },
    {
      label: t('Failed'),
      value: formatNumber(summary.sync_failed, locale),
      tone: summary.sync_failed > 0 ? 'destructive' : 'success',
    },
  ]

  const volumeDetails: StatCardDetail[] = [
    {
      label: t('Archived mappings'),
      value: formatNumber(summary.mapping_archived, locale),
      tone: 'muted',
    },
    {
      label: t('Skipped pushes'),
      value: formatNumber(summary.push_skipped, locale),
      tone: 'muted',
    },
  ]

  return (
    <div className='min-w-0 space-y-4'>
      <DashboardGuide
        summary={t(
          'Operational health of channel delivery mappings, push execution reliability, and background synchronization jobs.'
        )}
        items={[
          {
            title: t('Delivery mappings'),
            description: t(
              'Live mapping state between master channels and downstream targets: Delivered (active), Pending/Waiting (queued), Failed (needs retry), and Archived (retired).'
            ),
          },
          {
            title: t('Push reliability'),
            description: t(
              'Measures create, group-update, repush, and bind calls sent to downstream sites within the selected 1/7/14/30-day window.'
            ),
          },
          {
            title: t('Sync jobs'),
            description: t(
              'Tracks background usage sync, supplier usage sync, and dashboard snapshot sync runs, including partial failures and average duration.'
            ),
          },
        ]}
      />

      {/* Toolbar */}
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='flex flex-wrap items-center gap-1.5'>
          {DISPATCH_WINDOW_OPTIONS.map((option) => (
            <Button
              key={option.days}
              variant={days === option.days ? 'secondary' : 'outline'}
              size='sm'
              className='h-8 text-xs'
              aria-pressed={days === option.days}
              onClick={() => setDays(option.days)}
            >
              {t(option.labelKey)}
            </Button>
          ))}
        </div>
        <div className='flex flex-wrap items-center gap-1.5'>
          <Button
            variant='outline'
            size='sm'
            className='h-8 text-xs'
            render={<Link to='/usage-logs/push' />}
          >
            {t('Push Logs')}
          </Button>
          <Button
            variant='outline'
            size='sm'
            className='h-8 text-xs'
            render={<Link to='/usage-logs/sync' />}
          >
            {t('Sync Logs')}
          </Button>
          <Button
            variant='ghost'
            size='sm'
            className='h-8 gap-1.5 text-xs'
            disabled={query.isFetching}
            onClick={() => {
              void query.refetch()
            }}
          >
            <RotateCw
              className={cn('size-3.5', query.isFetching && 'animate-spin')}
              aria-hidden='true'
            />
            <span>{t('Refresh')}</span>
          </Button>
        </div>
      </div>

      {/* KPI Grid */}
      <div className='grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4'>
        <div className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t('Delivered mappings')}
            tooltip={t(
              'Active channel-to-downstream mappings in Delivered (ok) state out of all non-archived mappings.'
            )}
            value={`${formatNumber(summary.mapping_ok, locale)} / ${formatNumber(summary.mapping_total, locale)}`}
            description={t('Active downstream delivery legs')}
            icon={GitBranch}
            tone='accent-1'
            iconTone='chart-1'
            details={mappingDetails}
          />
        </div>
        <div className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t('Push success rate')}
            tooltip={t(
              'Percentage of non-skipped push attempts (create, update group, repush, bind) that succeeded in the selected window.'
            )}
            value={pushRateValue}
            description={`${t('Avg duration')}: ${formatDurationMs(summary.push_avg_duration_ms, locale)}`}
            icon={Send}
            tone='accent-2'
            iconTone={summary.push_failed > 0 ? 'warning' : 'success'}
            details={pushDetails}
          />
        </div>
        <div className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t('Sync success rate')}
            tooltip={t(
              'Percentage of background sync jobs (usage sync, supplier sync, dashboard sync) that completed cleanly without partial or full failure.'
            )}
            value={syncRateValue}
            description={`${t('Avg duration')}: ${formatDurationMs(summary.sync_avg_duration_ms, locale)}`}
            icon={RefreshCw}
            tone='accent-3'
            iconTone={summary.sync_failed > 0 ? 'destructive' : 'info'}
            details={syncDetails}
          />
        </div>
        <div className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t('Operations volume')}
            tooltip={t(
              'Total push attempts vs total background sync job executions recorded in the selected window.'
            )}
            value={`${formatNumber(summary.push_total, locale)} / ${formatNumber(summary.sync_total, locale)}`}
            description={t('Push attempts / sync runs in selected window')}
            icon={Activity}
            tone='accent-1'
            iconTone='chart-2'
            details={volumeDetails}
          />
        </div>
      </div>

      {/* Push & Sync Trends */}
      <div className='grid grid-cols-1 gap-4 xl:grid-cols-2'>
        <AnalyticsBarChart
          title={
            <span className='flex items-center gap-2'>
              <IconBadge tone='info' size='sm'>
                <Send />
              </IconBadge>
              <span>{t('Push delivery trend')}</span>
            </span>
          }
          description={t('Downstream push outcomes over time')}
          data={pushTrendData}
          seriesOrder={[successLabel, retryLabel, failedLabel]}
          colors={['#10b981', '#f59e0b', '#ef4444']}
          stacked
          empty={!hasPushTrend}
          emptyMessage={t('No push activity recorded in this window')}
          heightClassName='h-64'
        />

        <AnalyticsBarChart
          title={
            <span className='flex items-center gap-2'>
              <IconBadge tone='success' size='sm'>
                <RefreshCw />
              </IconBadge>
              <span>{t('Sync execution trend')}</span>
            </span>
          }
          description={t('Usage and dashboard synchronization job outcomes')}
          data={syncTrendData}
          seriesOrder={[successLabel, partialLabel, failedLabel]}
          colors={['#10b981', '#f59e0b', '#ef4444']}
          stacked
          empty={!hasSyncTrend}
          emptyMessage={t('No sync runs recorded in this window')}
          heightClassName='h-64'
        />
      </div>

      {/* Delivery Mappings by Downstream */}
      <PanelWrapper
        title={
          <span className='flex items-center gap-2'>
            <IconBadge tone='chart-1' size='sm'>
              <GitBranch />
            </IconBadge>
            <span>{t('Delivery mappings by downstream')}</span>
          </span>
        }
        description={t('Current distribution of dispatch mapping states')}
        empty={data.mappings_by_downstream.length === 0}
        emptyMessage={t('No dispatch mappings found')}
        height='h-40'
      >
        <StaticDataTable
          data={data.mappings_by_downstream}
          getRowKey={(row) => row.downstream}
          tableProps={{ 'aria-label': t('Delivery mappings by downstream') }}
          tableClassName='min-w-[600px]'
          emptyContent={<EmptyState title={t('No data available')} />}
          columns={[
            {
              id: 'downstream',
              header: t('Downstream'),
              cell: (row) => (
                <span className='font-medium'>
                  {row.downstream === '-' ? t('Unassigned') : row.downstream}
                </span>
              ),
            },
            {
              id: 'total',
              header: t('Total'),
              className: 'text-right',
              cellClassName: 'text-right tabular-nums',
              cell: (row) => formatNumber(row.total, locale),
            },
            {
              id: 'ok',
              header: t('Delivered'),
              className: 'text-right',
              cellClassName: 'text-right text-success font-medium tabular-nums',
              cell: (row) => formatNumber(row.ok, locale),
            },
            {
              id: 'pending',
              header: t('Pending'),
              className: 'text-right',
              cellClassName: 'text-right text-warning tabular-nums',
              cell: (row) => formatNumber(row.pending, locale),
            },
            {
              id: 'waiting',
              header: t('Waiting'),
              className: 'text-right',
              cellClassName: 'text-muted-foreground text-right tabular-nums',
              cell: (row) => formatNumber(row.waiting, locale),
            },
            {
              id: 'failed',
              header: t('Dispatch failed'),
              className: 'text-right',
              cellClassName: 'text-right text-destructive tabular-nums',
              cell: (row) => formatNumber(row.failed, locale),
            },
            {
              id: 'archived',
              header: t('Archived'),
              className: 'text-right',
              cellClassName: 'text-muted-foreground text-right tabular-nums',
              cell: (row) => formatNumber(row.archived, locale),
            },
          ]}
        />
      </PanelWrapper>

      {/* Push by Downstream & Action */}
      <div className='grid grid-cols-1 gap-4 xl:grid-cols-2'>
        <PanelWrapper
          title={
            <span className='flex items-center gap-2'>
              <IconBadge tone='info' size='sm'>
                <Send />
              </IconBadge>
              <span>{t('Push reliability by downstream')}</span>
            </span>
          }
          description={t(
            'Delivery attempts, success rate, and average latency per downstream'
          )}
          empty={data.push_by_downstream.length === 0}
          emptyMessage={t('No push activity recorded in this window')}
          height='h-44'
        >
          <StaticDataTable
            data={data.push_by_downstream}
            getRowKey={(row) => row.downstream}
            tableProps={{ 'aria-label': t('Push reliability by downstream') }}
            tableClassName='min-w-[520px]'
            emptyContent={<EmptyState title={t('No data available')} />}
            columns={[
              {
                id: 'downstream',
                header: t('Downstream'),
                cell: (row) => (
                  <span className='font-medium'>
                    {row.downstream === '-' ? t('Unassigned') : row.downstream}
                  </span>
                ),
              },
              {
                id: 'total',
                header: t('Total'),
                className: 'text-right',
                cellClassName: 'text-right tabular-nums',
                cell: (row) => formatNumber(row.total, locale),
              },
              {
                id: 'success',
                header: t('Succeeded'),
                className: 'text-right',
                cellClassName: 'text-right text-success tabular-nums',
                cell: (row) => formatNumber(row.success, locale),
              },
              {
                id: 'retry',
                header: t('Retried'),
                className: 'text-right',
                cellClassName: 'text-right text-warning tabular-nums',
                cell: (row) => formatNumber(row.retry, locale),
              },
              {
                id: 'failed',
                header: t('Failed'),
                className: 'text-right',
                cellClassName: 'text-right text-destructive tabular-nums',
                cell: (row) => formatNumber(row.failed, locale),
              },
              {
                id: 'rate',
                header: t('Success rate'),
                className: 'text-right',
                cellClassName: 'text-right font-mono text-xs tabular-nums',
                cell: (row) =>
                  formatRate(
                    row.success,
                    row.success + row.retry + row.failed,
                    locale
                  ),
              },
              {
                id: 'duration',
                header: t('Avg duration'),
                className: 'text-right',
                cellClassName:
                  'text-muted-foreground text-right font-mono text-xs whitespace-nowrap tabular-nums',
                cell: (row) => formatDurationMs(row.avg_duration_ms, locale),
              },
            ]}
          />
        </PanelWrapper>

        <PanelWrapper
          title={
            <span className='flex items-center gap-2'>
              <IconBadge tone='chart-3' size='sm'>
                <CheckCircle2 />
              </IconBadge>
              <span>{t('Push breakdown by action')}</span>
            </span>
          }
          description={t(
            'Distribution of create, group update, repush, and bind operations'
          )}
          empty={data.push_by_action.length === 0}
          emptyMessage={t('No push activity recorded in this window')}
          height='h-44'
        >
          <StaticDataTable
            data={data.push_by_action}
            getRowKey={(row) => row.action}
            tableProps={{ 'aria-label': t('Push breakdown by action') }}
            tableClassName='min-w-[420px]'
            emptyContent={<EmptyState title={t('No data available')} />}
            columns={[
              {
                id: 'action',
                header: t('Action'),
                cell: (row) => {
                  const key = PUSH_ACTION_LABEL_KEYS[row.action]
                  return (
                    <span className='font-medium'>
                      {key ? t(key) : row.action}
                    </span>
                  )
                },
              },
              {
                id: 'total',
                header: t('Total'),
                className: 'text-right',
                cellClassName: 'text-right tabular-nums',
                cell: (row) => formatNumber(row.total, locale),
              },
              {
                id: 'success',
                header: t('Succeeded'),
                className: 'text-right',
                cellClassName: 'text-right text-success tabular-nums',
                cell: (row) => formatNumber(row.success, locale),
              },
              {
                id: 'retry',
                header: t('Retried'),
                className: 'text-right',
                cellClassName: 'text-right text-warning tabular-nums',
                cell: (row) => formatNumber(row.retry, locale),
              },
              {
                id: 'failed',
                header: t('Failed'),
                className: 'text-right',
                cellClassName: 'text-right text-destructive tabular-nums',
                cell: (row) => formatNumber(row.failed, locale),
              },
            ]}
          />
        </PanelWrapper>
      </div>

      {/* Sync by Job Type */}
      <PanelWrapper
        title={
          <span className='flex items-center gap-2'>
            <IconBadge tone='success' size='sm'>
              <RefreshCw />
            </IconBadge>
            <span>{t('Sync reliability by job type')}</span>
          </span>
        }
        description={t(
          'Execution volume, success rate, and average duration per sync job'
        )}
        empty={data.sync_by_type.length === 0}
        emptyMessage={t('No sync runs recorded in this window')}
        height='h-40'
      >
        <StaticDataTable
          data={data.sync_by_type}
          getRowKey={(row) => row.sync_type}
          tableProps={{ 'aria-label': t('Sync reliability by job type') }}
          tableClassName='min-w-[540px]'
          emptyContent={<EmptyState title={t('No data available')} />}
          columns={[
            {
              id: 'sync_type',
              header: t('Sync type'),
              cell: (row) => {
                const key = SYNC_TYPE_LABEL_KEYS[row.sync_type]
                return (
                  <span className='font-medium'>
                    {key ? t(key) : row.sync_type}
                  </span>
                )
              },
            },
            {
              id: 'total',
              header: t('Total'),
              className: 'text-right',
              cellClassName: 'text-right tabular-nums',
              cell: (row) => formatNumber(row.total, locale),
            },
            {
              id: 'success',
              header: t('Succeeded'),
              className: 'text-right',
              cellClassName: 'text-right text-success tabular-nums',
              cell: (row) => formatNumber(row.success, locale),
            },
            {
              id: 'partial',
              header: t('Partial'),
              className: 'text-right',
              cellClassName: 'text-right text-warning tabular-nums',
              cell: (row) => formatNumber(row.partial, locale),
            },
            {
              id: 'failed',
              header: t('Failed'),
              className: 'text-right',
              cellClassName: 'text-right text-destructive tabular-nums',
              cell: (row) => formatNumber(row.failed, locale),
            },
            {
              id: 'rate',
              header: t('Success rate'),
              className: 'text-right',
              cellClassName: 'text-right font-mono text-xs tabular-nums',
              cell: (row) => formatRate(row.success, row.total, locale),
            },
            {
              id: 'duration',
              header: t('Avg duration'),
              className: 'text-right',
              cellClassName:
                'text-muted-foreground text-right font-mono text-xs whitespace-nowrap tabular-nums',
              cell: (row) => formatDurationMs(row.avg_duration_ms, locale),
            },
          ]}
        />
      </PanelWrapper>
    </div>
  )
}
