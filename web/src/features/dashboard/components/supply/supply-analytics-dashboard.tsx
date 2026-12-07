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
  AlertTriangle,
  Cloud,
  Globe,
  Layers,
  RadioTower,
  RotateCw,
  ShieldAlert,
  TrendingUp,
} from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { IconBadge } from '@/components/ui/icon-badge'
import { toIntlLocale } from '@/i18n/languages'
import { formatBillingCurrencyFromUSD } from '@/lib/currency'
import { formatNumber } from '@/lib/format'
import { createServerError } from '@/lib/server-error-message'
import { formatChartTime } from '@/lib/time'
import { cn } from '@/lib/utils'

import { getHubSupplyAnalytics } from '../../api'
import {
  AnalyticsBarChart,
  type AnalyticsBarPoint,
} from '../ui/analytics-bar-chart'
import { PanelWrapper } from '../ui/panel-wrapper'
import { StatCard, type StatCardDetail } from '../ui/stat-card'

const SUPPLY_WINDOW_OPTIONS = [
  { days: 7, labelKey: '7 Days' },
  { days: 14, labelKey: '14 Days' },
  { days: 30, labelKey: '30 Days' },
] as const

type SupplyWindowDays = (typeof SUPPLY_WINDOW_OPTIONS)[number]['days']

export function SupplyAnalyticsDashboard() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [days, setDays] = useState<SupplyWindowDays>(14)

  const query = useQuery({
    queryKey: ['dashboard', 'supply-analytics', days],
    queryFn: async ({ signal }) => {
      const response = await getHubSupplyAnalytics(days, signal)
      if (!response.success || !response.data) {
        throw createServerError(response, t('Failed to load supply analytics'))
      }
      return {
        data: response.data,
        quotaPerUnit: response.quota_per_unit ?? 500000,
      }
    },
    refetchInterval: 60_000,
    staleTime: 30_000,
    meta: { errorToast: false },
  })

  const addedLabel = t('Added channels')
  const deadLabel = t('Marked dead')

  const lifecycleChartData = useMemo<AnalyticsBarPoint[]>(() => {
    const points = query.data?.data.lifecycle_trend ?? []
    const rows: AnalyticsBarPoint[] = []
    for (const point of points) {
      const label = formatChartTime(point.day_start, 'day')
      rows.push({ time: label, series: addedLabel, value: point.added })
      rows.push({ time: label, series: deadLabel, value: point.dead })
    }
    return rows
  }, [addedLabel, deadLabel, query.data])

  const hasLifecycleActivity = useMemo(
    () =>
      (query.data?.data.lifecycle_trend ?? []).some(
        (point) => point.added > 0 || point.dead > 0
      ),
    [query.data]
  )

  if (query.isPending) {
    return <LoadingState />
  }

  if (query.isError || !query.data) {
    return (
      <ErrorState
        title={t('Failed to load supply analytics')}
        onRetry={() => {
          void query.refetch()
        }}
      />
    )
  }

  const { data, quotaPerUnit } = query.data
  const summary = data.summary

  const formatMoney = (quota: number) =>
    formatBillingCurrencyFromUSD(quota / quotaPerUnit, {
      locale,
      abbreviate: false,
      digitsLarge: 4,
      digitsSmall: 6,
    })

  const enabledPct =
    summary.total > 0 ? Math.round((summary.enabled / summary.total) * 100) : 0
  const unprobedAzure = Math.max(0, summary.azure_total - summary.azure_probed)
  const netDelta = summary.added_in_window - summary.died_in_window
  const netDeltaDisplay =
    netDelta > 0
      ? `+${formatNumber(netDelta, locale)}`
      : formatNumber(netDelta, locale)

  const activeDetails: StatCardDetail[] = [
    {
      label: t('Auto-disabled'),
      value: formatNumber(summary.auto_disabled, locale),
      tone: summary.auto_disabled > 0 ? 'destructive' : 'success',
    },
    {
      label: t('Manually disabled'),
      value: formatNumber(summary.manually_disabled, locale),
      tone: 'muted',
    },
  ]

  const queueDeadDetails: StatCardDetail[] = [
    {
      label: t('Pending group'),
      value: formatNumber(summary.staging, locale),
      tone: summary.staging > 0 ? 'warning' : 'muted',
    },
    {
      label: t('Dead / settled'),
      value: formatNumber(summary.dead, locale),
      tone: 'default',
    },
  ]

  const azureDetails: StatCardDetail[] = [
    {
      label: t('PTU channels'),
      value: formatNumber(summary.azure_ptu, locale),
      tone: 'success',
    },
    {
      label: t('Unprobed'),
      value: formatNumber(unprobedAzure, locale),
      tone: unprobedAzure > 0 ? 'warning' : 'muted',
    },
  ]

  const turnoverDetails: StatCardDetail[] = [
    {
      label: t('Added channels'),
      value: `+${formatNumber(summary.added_in_window, locale)}`,
      tone: 'success',
    },
    {
      label: t('Marked dead'),
      value: formatNumber(summary.died_in_window, locale),
      tone: summary.died_in_window > 0 ? 'destructive' : 'muted',
    },
  ]

  const maxTierTotal = Math.max(
    1,
    ...data.azure_tiers.map((tier) => tier.total)
  )

  return (
    <div className='min-w-0 space-y-4'>
      {/* Toolbar */}
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='flex flex-wrap items-center gap-2'>
          <div className='flex items-center gap-1.5'>
            {SUPPLY_WINDOW_OPTIONS.map((option) => (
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
          <span className='text-muted-foreground text-xs'>
            {data.scope === 'all'
              ? t('Showing global channel supply inventory')
              : t(
                  'Showing channels owned by your account and your sub-accounts'
                )}
          </span>
        </div>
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

      {/* KPI Grid */}
      <div className='grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4'>
        <div className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t('Channels active')}
            value={`${formatNumber(summary.enabled, locale)} / ${formatNumber(summary.total, locale)}`}
            description={t('{{pct}}% of total channels enabled', {
              pct: formatNumber(enabledPct, locale),
            })}
            icon={RadioTower}
            tone='accent-1'
            iconTone='chart-1'
            details={activeDetails}
          />
        </div>
        <div className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t('Pending & dead channels')}
            value={formatNumber(summary.staging + summary.dead, locale)}
            description={t('Awaiting dispatch grouping or finalized as dead')}
            icon={AlertTriangle}
            tone='accent-2'
            iconTone={summary.staging > 0 ? 'warning' : 'chart-2'}
            details={queueDeadDetails}
          />
        </div>
        <div className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t('Azure probe coverage')}
            value={`${formatNumber(summary.azure_probed, locale)} / ${formatNumber(summary.azure_total, locale)}`}
            description={t('Azure channels with tier or region metadata')}
            icon={Cloud}
            tone='accent-3'
            iconTone='info'
            details={azureDetails}
          />
        </div>
        <div className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t('Net channel change')}
            value={netDeltaDisplay}
            description={t('Added minus marked dead in the last {{days}} days', {
              days: formatNumber(days, locale),
            })}
            icon={TrendingUp}
            tone='accent-1'
            iconTone={netDelta >= 0 ? 'success' : 'destructive'}
            details={turnoverDetails}
          />
        </div>
      </div>

      {/* Added vs Dead Trend */}
      <AnalyticsBarChart
        title={
          <span className='flex items-center gap-2'>
            <IconBadge tone='chart-1' size='sm'>
              <TrendingUp />
            </IconBadge>
            <span>{t('Channel additions & death trend')}</span>
          </span>
        }
        description={t(
          'Daily newly uploaded channels compared against channels marked dead'
        )}
        data={lifecycleChartData}
        seriesOrder={[addedLabel, deadLabel]}
        colors={['#10b981', '#ef4444']}
        stacked={false}
        empty={!hasLifecycleActivity}
        emptyMessage={t('No channel additions or deaths recorded in this window')}
        heightClassName='h-64'
      />

      {/* Source Breakdown */}
      <PanelWrapper
        title={
          <span className='flex items-center gap-2'>
            <IconBadge tone='chart-2' size='sm'>
              <Layers />
            </IconBadge>
            <span>{t('Inventory by channel source')}</span>
          </span>
        }
        description={t(
          'Channel availability, status breakdown, and cumulative usage per source'
        )}
        empty={data.by_source.length === 0}
        emptyMessage={t('No channels found')}
        height='h-40'
      >
        <StaticDataTable
          data={data.by_source}
          getRowKey={(row) => row.source}
          tableProps={{ 'aria-label': t('Inventory by channel source') }}
          tableClassName='min-w-[680px]'
          emptyContent={<EmptyState title={t('No data available')} />}
          columns={[
            {
              id: 'source',
              header: t('Channel source'),
              cell: (row) => (
                <span className='font-mono text-xs font-medium'>
                  {row.source}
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
              id: 'enabled',
              header: t('Enabled'),
              className: 'text-right',
              cellClassName: 'text-right text-success font-medium tabular-nums',
              cell: (row) => formatNumber(row.enabled, locale),
            },
            {
              id: 'auto_disabled',
              header: t('Auto-disabled'),
              className: 'text-right',
              cellClassName: 'text-right text-destructive tabular-nums',
              cell: (row) => formatNumber(row.auto_disabled, locale),
            },
            {
              id: 'staging',
              header: t('Pending group'),
              className: 'text-right',
              cellClassName: 'text-right text-warning tabular-nums',
              cell: (row) => formatNumber(row.staging, locale),
            },
            {
              id: 'dead',
              header: t('Dead / settled'),
              className: 'text-right',
              cellClassName: 'text-muted-foreground text-right tabular-nums',
              cell: (row) => formatNumber(row.dead, locale),
            },
            {
              id: 'used_quota',
              header: t('Cumulative consumption'),
              className: 'text-right',
              cellClassName: 'text-right whitespace-nowrap tabular-nums',
              cell: (row) => formatMoney(row.used_quota),
            },
          ]}
        />
      </PanelWrapper>

      {/* Azure Tiers & Regions */}
      <div className='grid grid-cols-1 gap-4 xl:grid-cols-2'>
        <PanelWrapper
          title={
            <span className='flex items-center gap-2'>
              <IconBadge tone='info' size='sm'>
                <Cloud />
              </IconBadge>
              <span>{t('Azure tier distribution')}</span>
            </span>
          }
          description={t(
            'Probed Azure tier and PTU breakdown across active and dead channels'
          )}
          empty={data.azure_tiers.length === 0}
          emptyMessage={t('No Azure channels available')}
          height='h-48'
        >
          <div className='space-y-3'>
            {data.azure_tiers.map((tier) => {
              const widthPct = Math.max(
                4,
                Math.round((tier.total / maxTierTotal) * 100)
              )
              const enabledWidthPct =
                tier.total > 0
                  ? Math.round((tier.enabled / tier.total) * 100)
                  : 0
              const tierLabel =
                tier.tier === 'unprobed' ? t('Unprobed') : tier.tier
              let tierVariant: 'info' | 'neutral' | 'success' = 'success'
              if (tier.tier === 'PTU') {
                tierVariant = 'info'
              } else if (tier.tier === 'unprobed') {
                tierVariant = 'neutral'
              }
              return (
                <div key={tier.tier} className='space-y-1'>
                  <div className='flex items-center justify-between gap-2 text-xs'>
                    <div className='flex items-center gap-2'>
                      <StatusBadge
                        label={tierLabel}
                        variant={tierVariant}
                        copyable={false}
                      />
                      <span className='text-muted-foreground tabular-nums'>
                        {t('Enabled')}: {formatNumber(tier.enabled, locale)} ·{' '}
                        {t('Dead / settled')}: {formatNumber(tier.dead, locale)}
                      </span>
                    </div>
                    <span className='font-mono font-semibold tabular-nums'>
                      {formatNumber(tier.total, locale)}
                    </span>
                  </div>
                  <div className='bg-muted/60 h-2 w-full overflow-hidden rounded-full'>
                    <div
                      className='bg-primary/25 h-full overflow-hidden rounded-full'
                      style={{ width: `${widthPct}%` }}
                    >
                      <div
                        className='bg-success h-full rounded-full'
                        style={{ width: `${enabledWidthPct}%` }}
                      />
                    </div>
                  </div>
                </div>
              )
            })}
          </div>
        </PanelWrapper>

        <PanelWrapper
          title={
            <span className='flex items-center gap-2'>
              <IconBadge tone='chart-3' size='sm'>
                <Globe />
              </IconBadge>
              <span>{t('Azure region distribution')}</span>
            </span>
          }
          description={t('Top Azure regions discovered by channel probing')}
          empty={data.azure_regions.length === 0}
          emptyMessage={t('No Azure region metadata available')}
          height='h-48'
        >
          <StaticDataTable
            data={data.azure_regions}
            getRowKey={(row) => row.region}
            tableProps={{ 'aria-label': t('Azure region distribution') }}
            tableClassName='min-w-[360px]'
            emptyContent={<EmptyState title={t('No data available')} />}
            columns={[
              {
                id: 'region',
                header: t('Region'),
                cell: (row) => (
                  <span className='font-mono text-xs font-medium'>
                    {row.region}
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
                id: 'enabled',
                header: t('Enabled'),
                className: 'text-right',
                cellClassName: 'text-right text-success tabular-nums',
                cell: (row) => formatNumber(row.enabled, locale),
              },
              {
                id: 'dead',
                header: t('Dead / settled'),
                className: 'text-right',
                cellClassName: 'text-muted-foreground text-right tabular-nums',
                cell: (row) => formatNumber(row.dead, locale),
              },
            ]}
          />
        </PanelWrapper>
      </div>

      {/* Ban Reasons Ranking */}
      <PanelWrapper
        title={
          <span className='flex items-center gap-2'>
            <IconBadge tone='destructive' size='sm'>
              <ShieldAlert />
            </IconBadge>
            <span>{t('Top downstream ban reasons')}</span>
          </span>
        }
        description={t(
          'Most frequent downstream disable reasons observed within the last {{days}} days',
          { days: formatNumber(days, locale) }
        )}
        empty={data.ban_reasons.length === 0}
        emptyMessage={t('No ban reasons recorded in this window')}
        height='h-40'
      >
        <StaticDataTable
          data={data.ban_reasons}
          getRowKey={(row) => row.reason}
          tableProps={{ 'aria-label': t('Top downstream ban reasons') }}
          tableClassName='min-w-[520px]'
          emptyContent={<EmptyState title={t('No data available')} />}
          columns={[
            {
              id: 'reason',
              header: t('Ban reason'),
              cell: (row) => (
                <span className='block max-w-2xl font-mono text-xs break-all'>
                  {row.reason}
                </span>
              ),
            },
            {
              id: 'channels',
              header: t('Affected channels'),
              className: 'text-right',
              cellClassName: 'text-right font-medium tabular-nums',
              cell: (row) => formatNumber(row.channel_count, locale),
            },
            {
              id: 'events',
              header: t('Events'),
              className: 'text-right',
              cellClassName: 'text-muted-foreground text-right tabular-nums',
              cell: (row) => formatNumber(row.event_count, locale),
            },
          ]}
        />
      </PanelWrapper>
    </div>
  )
}
