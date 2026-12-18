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
  Activity,
  AlertCircle,
  Coins,
  Cpu,
  Globe,
  RotateCw,
} from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge, type StatusVariant } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { IconBadge } from '@/components/ui/icon-badge'
import { toIntlLocale } from '@/i18n/languages'
import { formatBillingCurrencyFromUSD } from '@/lib/currency'
import { formatCompactNumber, formatNumber } from '@/lib/format'
import { createServerError } from '@/lib/server-error-message'
import {
  computeTimeRange,
  getRollingDateRange,
  type TimeGranularity,
} from '@/lib/time'
import { cn } from '@/lib/utils'

import { getDownstreamUsage, type DownstreamUsageSite } from '../../api'
import { DEFAULT_DASHBOARD_CHART_PREFERENCES } from '../../constants'
import type { DashboardFilters, QuotaDataItem } from '../../types'
import { ConsumptionDistributionChart } from '../models/consumption-distribution-chart'
import { ModelsFilter } from '../models/models-filter-dialog'
import { formatOverviewTimestamp } from '../overview/format'
import { DashboardGuide } from '../ui/dashboard-guide'
import { PanelWrapper } from '../ui/panel-wrapper'
import { StatCard, type StatCardDetail } from '../ui/stat-card'

const QUICK_RANGE_OPTIONS = [
  { days: 1, granularity: 'hour' as TimeGranularity, labelKey: '1 Day' },
  { days: 7, granularity: 'day' as TimeGranularity, labelKey: '7 Days' },
  { days: 14, granularity: 'day' as TimeGranularity, labelKey: '14 Days' },
  { days: 30, granularity: 'day' as TimeGranularity, labelKey: '30 Days' },
] as const

type QuickRangeDays = (typeof QUICK_RANGE_OPTIONS)[number]['days']
type ChartGroupMode = 'site' | 'model'

interface SiteSummaryRow {
  name: string
  enabled: boolean
  statisticsMode: string
  updatedAt: number
  error: string
  quota: number
  requests: number
  tokens: number
  modelCount: number
  sharePct: number
}

interface ModelSummaryRow {
  model: string
  quota: number
  requests: number
  tokens: number
  siteCount: number
  sharePct: number
}

function getSiteStatusBadge(
  site: SiteSummaryRow,
  t: (key: string) => string
): { label: string; variant: StatusVariant } {
  if (!site.enabled) {
    return { label: t('Disabled'), variant: 'neutral' }
  }
  if (site.error) {
    return { label: t('Sync error'), variant: 'danger' }
  }
  if (site.statisticsMode === 'none') {
    return { label: t('Push only'), variant: 'info' }
  }
  if (site.updatedAt > 0) {
    return { label: t('Healthy'), variant: 'success' }
  }
  return { label: t('Pending sync'), variant: 'warning' }
}

function buildRangeFilters(days: QuickRangeDays): DashboardFilters {
  const { start, end } = getRollingDateRange(days)
  const granularity: TimeGranularity = days === 1 ? 'hour' : 'day'
  return {
    start_timestamp: start,
    end_timestamp: end,
    time_granularity: granularity,
    username: '',
  }
}

export function DownstreamAnalyticsDashboard() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)

  const [quickDays, setQuickDays] = useState<QuickRangeDays | null>(7)
  const [filters, setFilters] = useState<DashboardFilters>(() =>
    buildRangeFilters(7)
  )
  const [selectedSite, setSelectedSite] = useState<string>('all')
  const [groupMode, setGroupMode] = useState<ChartGroupMode>('site')

  const range = useMemo(
    () =>
      computeTimeRange(
        quickDays ?? 7,
        filters.start_timestamp,
        filters.end_timestamp
      ),
    [filters.end_timestamp, filters.start_timestamp, quickDays]
  )

  const query = useQuery({
    queryKey: ['downstream-usage', range.start_timestamp, range.end_timestamp],
    queryFn: async ({ signal }) => {
      const response = await getDownstreamUsage(range, signal)
      if (!response.success) {
        throw createServerError(
          response,
          t('Downstream statistics are not available yet')
        )
      }
      return {
        sites: response.data ?? [],
        quotaPerUnit: response.quota_per_unit ?? 500000,
      }
    },
    refetchInterval: 60_000,
    staleTime: 30_000,
    meta: { errorToast: false },
  })

  const sites = useMemo(() => query.data?.sites ?? [], [query.data])
  const quotaPerUnit = query.data?.quotaPerUnit ?? 500000

  const effectiveSelectedSite = useMemo(() => {
    if (selectedSite === 'all') return 'all'
    return sites.some((site) => site.name === selectedSite)
      ? selectedSite
      : 'all'
  }, [selectedSite, sites])

  const filteredSites = useMemo<DownstreamUsageSite[]>(() => {
    if (effectiveSelectedSite === 'all') return sites
    return sites.filter((site) => site.name === effectiveSelectedSite)
  }, [effectiveSelectedSite, sites])

  const analytics = useMemo(() => {
    let totalQuota = 0
    let totalRequests = 0
    let totalTokens = 0
    let healthySites = 0
    let errorSites = 0
    let pushOnlySites = 0

    const siteRawRows: Omit<SiteSummaryRow, 'sharePct'>[] = []
    const modelMap = new Map<
      string,
      { quota: number; requests: number; tokens: number; sites: Set<string> }
    >()

    for (const site of sites) {
      const enabled = site.enabled !== false
      const statisticsMode = site.statistics_mode ?? ''
      if (enabled) {
        if (site.error) {
          errorSites++
        } else if (statisticsMode === 'none') {
          pushOnlySites++
        } else if (site.updated_at > 0) {
          healthySites++
        }
      }
      let siteQuota = 0
      let siteRequests = 0
      let siteTokens = 0
      const siteModels = new Set<string>()
      for (const point of site.data) {
        siteQuota += point.quota ?? 0
        siteRequests += point.count ?? 0
        siteTokens += point.token_used ?? 0
        if (point.model_name) {
          siteModels.add(point.model_name)
        }
      }
      siteRawRows.push({
        name: site.name,
        enabled,
        statisticsMode,
        updatedAt: site.updated_at,
        error: site.error,
        quota: siteQuota,
        requests: siteRequests,
        tokens: siteTokens,
        modelCount: siteModels.size,
      })
    }

    const allSitesQuota = siteRawRows.reduce((sum, row) => sum + row.quota, 0)
    const siteRows: SiteSummaryRow[] = siteRawRows
      .map((row) => ({
        ...row,
        sharePct: allSitesQuota > 0 ? (row.quota / allSitesQuota) * 100 : 0,
      }))
      .sort((a, b) => b.quota - a.quota || a.name.localeCompare(b.name))

    for (const site of filteredSites) {
      for (const point of site.data) {
        const quota = point.quota ?? 0
        const reqs = point.count ?? 0
        const tokens = point.token_used ?? 0
        totalQuota += quota
        totalRequests += reqs
        totalTokens += tokens

        const modelName = point.model_name || t('Unknown')
        const existing = modelMap.get(modelName)
        if (existing) {
          existing.quota += quota
          existing.requests += reqs
          existing.tokens += tokens
          existing.sites.add(site.name)
        } else {
          modelMap.set(modelName, {
            quota,
            requests: reqs,
            tokens,
            sites: new Set([site.name]),
          })
        }
      }
    }

    const modelRows: ModelSummaryRow[] = [...modelMap.entries()]
      .map(([model, agg]) => ({
        model,
        quota: agg.quota,
        requests: agg.requests,
        tokens: agg.tokens,
        siteCount: agg.sites.size,
        sharePct: totalQuota > 0 ? (agg.quota / totalQuota) * 100 : 0,
      }))
      .sort((a, b) => b.quota - a.quota || a.model.localeCompare(b.model))

    const chartData: QuotaDataItem[] = []
    const effectiveMode: ChartGroupMode =
      effectiveSelectedSite !== 'all' ? 'model' : groupMode
    for (const site of filteredSites) {
      for (const point of site.data) {
        chartData.push({
          ...point,
          model_name:
            effectiveMode === 'site'
              ? site.name
              : point.model_name || t('Unknown'),
        })
      }
    }

    return {
      totalQuota,
      totalRequests,
      totalTokens,
      healthySites,
      errorSites,
      pushOnlySites,
      siteRows,
      modelRows,
      topModel: modelRows[0] ?? null,
      chartData,
      effectiveMode,
    }
  }, [effectiveSelectedSite, filteredSites, groupMode, sites, t])

  const formatMoney = (quota: number) =>
    formatBillingCurrencyFromUSD(quota / quotaPerUnit, {
      locale,
      abbreviate: false,
      digitsLarge: 4,
      digitsSmall: 6,
    })

  const formatPct = (pct: number) =>
    `${formatNumber(Number(pct.toFixed(1)), locale)}%`

  const handleQuickRange = (days: QuickRangeDays) => {
    setQuickDays(days)
    setFilters(buildRangeFilters(days))
  }

  const handleCustomFilterChange = (nextFilters: DashboardFilters) => {
    setQuickDays(null)
    setFilters(nextFilters)
  }

  const handleResetFilters = () => {
    handleQuickRange(7)
  }

  if (query.isPending) {
    return <LoadingState />
  }

  if (query.isError) {
    return (
      <ErrorState
        title={t('Downstream statistics are not available yet')}
        onRetry={() => {
          void query.refetch()
        }}
      />
    )
  }

  const spanSeconds = Math.max(0, range.end_timestamp - range.start_timestamp)
  const chartGranularity: TimeGranularity =
    filters.time_granularity ?? (spanSeconds <= 2 * 86400 ? 'hour' : 'day')

  const avgTokensPerReq =
    analytics.totalRequests > 0
      ? Math.round(analytics.totalTokens / analytics.totalRequests)
      : 0

  const errorSiteList = filteredSites.filter((site) => Boolean(site.error))

  const consumptionDetails: StatCardDetail[] = [
    {
      label: t('Synced sites'),
      value: `${formatNumber(analytics.healthySites, locale)} / ${formatNumber(sites.length, locale)}`,
      tone: analytics.errorSites > 0 ? 'warning' : 'success',
    },
    {
      label: t('Active models'),
      value: formatNumber(analytics.modelRows.length, locale),
      tone: 'default',
    },
  ]

  const requestDetails: StatCardDetail[] = [
    {
      label: t('Total tokens'),
      value: formatCompactNumber(analytics.totalTokens, locale),
      tone: 'default',
    },
    {
      label: t('Avg tokens / req'),
      value:
        avgTokensPerReq > 0
          ? formatCompactNumber(avgTokensPerReq, locale)
          : '—',
      tone: 'muted',
    },
  ]

  const topModelDetails: StatCardDetail[] = [
    {
      label: t('Consumption'),
      value: analytics.topModel ? formatMoney(analytics.topModel.quota) : '—',
      tone: 'success',
    },
    {
      label: t('Share'),
      value: analytics.topModel ? formatPct(analytics.topModel.sharePct) : '—',
      tone: 'default',
    },
  ]

  const siteHealthDetails: StatCardDetail[] = [
    {
      label: t('Sync error'),
      value: formatNumber(analytics.errorSites, locale),
      tone: analytics.errorSites > 0 ? 'destructive' : 'success',
    },
    {
      label: t('Push only'),
      value: formatNumber(analytics.pushOnlySites, locale),
      tone: 'muted',
    },
  ]

  let distributionChartTitle = `${effectiveSelectedSite} · ${t('Quota Distribution')}`
  if (effectiveSelectedSite === 'all') {
    distributionChartTitle =
      analytics.effectiveMode === 'site'
        ? `${t('Downstream sites')} · ${t('Quota Distribution')}`
        : `${t('Downstream models')} · ${t('Quota Distribution')}`
  }

  return (
    <div className='min-w-0 space-y-4'>
      <DashboardGuide
        summary={t(
          'Hourly model, request, and token statistics pulled directly from each downstream New API site for the selected time window.'
        )}
        items={[
          {
            title: t('Data source'),
            description: t(
              'Collected by periodic dashboard snapshot syncs from downstream sites’ /api/data endpoints, grouped by site and model.'
            ),
          },
          {
            title: t('Difference from Consumption totals'),
            description: t(
              'Consumption totals reads master channel usage counters across all time for settlement reconciliation; this view shows site-level model traffic inside the chosen window.'
            ),
          },
          {
            title: t('Push-only & Sync error sites'),
            description: t(
              'Push-only sites receive channels without exposing dashboard stats; sites with sync errors retain their last successful snapshot until connectivity recovers.'
            ),
          },
        ]}
      />

      {/* Filter toolbar */}
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='flex flex-wrap items-center gap-1.5'>
          {QUICK_RANGE_OPTIONS.map((option) => (
            <Button
              key={option.days}
              variant={quickDays === option.days ? 'secondary' : 'outline'}
              size='sm'
              className='h-8 text-xs'
              aria-pressed={quickDays === option.days}
              onClick={() => handleQuickRange(option.days)}
            >
              {t(option.labelKey)}
            </Button>
          ))}
          <ModelsFilter
            preferences={DEFAULT_DASHBOARD_CHART_PREFERENCES}
            currentFilters={filters}
            onFilterChange={handleCustomFilterChange}
            onReset={handleResetFilters}
            timeOnly
            titleKey='Downstream time range'
            descriptionKey='Filter downstream site consumption by synced hourly statistics.'
          />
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

      {/* Dynamic downstream site selector */}
      {sites.length > 0 && (
        <div className='flex flex-wrap items-center gap-1.5'>
          <Button
            variant={effectiveSelectedSite === 'all' ? 'secondary' : 'outline'}
            size='sm'
            className='h-7 text-xs'
            aria-pressed={effectiveSelectedSite === 'all'}
            onClick={() => setSelectedSite('all')}
          >
            {t('All downstream sites')} ({formatNumber(sites.length, locale)})
          </Button>
          {analytics.siteRows.map((site) => (
            <Button
              key={site.name}
              variant={
                effectiveSelectedSite === site.name ? 'secondary' : 'outline'
              }
              size='sm'
              className='h-7 gap-1.5 text-xs'
              aria-pressed={effectiveSelectedSite === site.name}
              onClick={() => setSelectedSite(site.name)}
            >
              <span>{site.name}</span>
              {site.error && (
                <AlertCircle
                  className='text-destructive size-3'
                  aria-hidden='true'
                />
              )}
            </Button>
          ))}
        </div>
      )}

      {/* Sync error notices */}
      {errorSiteList.length > 0 && (
        <div className='space-y-1.5'>
          {errorSiteList.map((site) => (
            <div
              key={site.name}
              role='alert'
              className='border-destructive/30 bg-destructive/10 text-destructive flex items-center gap-2 rounded-xl border px-3 py-2 text-xs'
            >
              <AlertCircle className='size-3.5 shrink-0' aria-hidden='true' />
              <span className='font-medium'>{site.name}:</span>
              <span className='truncate'>
                {t('Downstream statistics sync failed')} ({site.error})
              </span>
            </div>
          ))}
        </div>
      )}

      {/* KPI cards */}
      <div className='grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4'>
        <div className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t('Downstream consumption')}
            tooltip={t(
              'Total quota reported by selected downstream sites’ hourly statistics within the chosen time range.'
            )}
            value={formatMoney(analytics.totalQuota)}
            description={
              effectiveSelectedSite === 'all'
                ? t('Aggregated across all downstream sites')
                : t('Scoped to {{site}}', { site: effectiveSelectedSite })
            }
            icon={Coins}
            tone='accent-1'
            iconTone='chart-1'
            details={consumptionDetails}
          />
        </div>
        <div className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t('Downstream requests')}
            tooltip={t(
              'Total API call count reported by selected downstream sites in the chosen window, along with total and per-request average tokens.'
            )}
            value={formatCompactNumber(analytics.totalRequests, locale)}
            description={t('Synced calls within selected period')}
            icon={Activity}
            tone='accent-2'
            iconTone='chart-2'
            details={requestDetails}
          />
        </div>
        <div className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t('Top model')}
            tooltip={t(
              'Model with the highest reported consumption in the current site and time range filter.'
            )}
            value={analytics.topModel ? analytics.topModel.model : '—'}
            description={t('Highest consumption model in range')}
            icon={Cpu}
            tone='accent-3'
            iconTone='chart-3'
            details={topModelDetails}
          />
        </div>
        <div className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t('Downstream sites')}
            tooltip={t(
              'Number of enabled downstream sites with healthy dashboard snapshot sync out of all configured sites.'
            )}
            value={`${formatNumber(analytics.healthySites, locale)} / ${formatNumber(sites.length, locale)}`}
            description={t('Healthy sites out of configured downstreams')}
            icon={Globe}
            tone='accent-1'
            iconTone={analytics.errorSites > 0 ? 'warning' : 'success'}
            details={siteHealthDetails}
          />
        </div>
      </div>

      {/* Main time-series distribution chart */}
      <ConsumptionDistributionChart
        title={distributionChartTitle}
        data={analytics.chartData}
        defaultChartType='bar'
        timeGranularity={chartGranularity}
        headerActions={
          effectiveSelectedSite === 'all' ? (
            <div className='flex items-center gap-1'>
              <Button
                variant={groupMode === 'site' ? 'secondary' : 'outline'}
                size='sm'
                className='h-7 text-xs'
                aria-pressed={groupMode === 'site'}
                onClick={() => setGroupMode('site')}
              >
                {t('By site')}
              </Button>
              <Button
                variant={groupMode === 'model' ? 'secondary' : 'outline'}
                size='sm'
                className='h-7 text-xs'
                aria-pressed={groupMode === 'model'}
                onClick={() => setGroupMode('model')}
              >
                {t('By model')}
              </Button>
            </div>
          ) : null
        }
      />

      {/* Breakdown tables */}
      <div className='grid grid-cols-1 gap-4 xl:grid-cols-2'>
        <PanelWrapper
          title={
            <span className='flex items-center gap-2'>
              <IconBadge tone='info' size='sm'>
                <Globe />
              </IconBadge>
              <span>{t('Downstream site comparison')}</span>
            </span>
          }
          description={t(
            'Synced quota, request volume, and freshness per downstream'
          )}
          empty={analytics.siteRows.length === 0}
          emptyMessage={t('No downstream sites configured')}
          height='h-48'
        >
          <StaticDataTable
            data={analytics.siteRows}
            getRowKey={(row) => row.name}
            tableProps={{ 'aria-label': t('Downstream site comparison') }}
            tableClassName='min-w-[560px]'
            emptyContent={<EmptyState title={t('No data available')} />}
            columns={[
              {
                id: 'name',
                header: t('Downstream'),
                cell: (row) => (
                  <Button
                    variant='link'
                    className='h-auto p-0 font-medium'
                    onClick={() =>
                      setSelectedSite((prev) =>
                        prev === row.name ? 'all' : row.name
                      )
                    }
                  >
                    {row.name}
                  </Button>
                ),
              },
              {
                id: 'status',
                header: t('Status'),
                cell: (row) => {
                  const badge = getSiteStatusBadge(row, t)
                  return (
                    <StatusBadge
                      label={badge.label}
                      variant={badge.variant}
                      showDot
                      copyable={false}
                    />
                  )
                },
              },
              {
                id: 'quota',
                header: t('Consumption'),
                className: 'text-right',
                cellClassName: 'text-right whitespace-nowrap tabular-nums',
                cell: (row) => formatMoney(row.quota),
              },
              {
                id: 'share',
                header: t('Share'),
                className: 'text-right',
                cellClassName: 'text-right whitespace-nowrap tabular-nums',
                cell: (row) => formatPct(row.sharePct),
              },
              {
                id: 'requests',
                header: t('Requests'),
                className: 'text-right',
                cellClassName: 'text-right whitespace-nowrap tabular-nums',
                cell: (row) => formatCompactNumber(row.requests, locale),
              },
              {
                id: 'updated_at',
                header: t('Last sync'),
                className: 'text-right',
                cellClassName:
                  'text-muted-foreground text-right whitespace-nowrap font-mono text-xs tabular-nums',
                cell: (row) => formatOverviewTimestamp(row.updatedAt, locale),
              },
            ]}
          />
        </PanelWrapper>

        <PanelWrapper
          title={
            <span className='flex items-center gap-2'>
              <IconBadge tone='chart-2' size='sm'>
                <Cpu />
              </IconBadge>
              <span>{t('Downstream model ranking')}</span>
            </span>
          }
          description={t(
            'Top models ranked by synced consumption across selected downstreams'
          )}
          empty={analytics.modelRows.length === 0}
          emptyMessage={t('No model usage recorded in this period')}
          height='h-48'
        >
          <StaticDataTable
            data={analytics.modelRows.slice(0, 20)}
            getRowKey={(row) => row.model}
            tableProps={{ 'aria-label': t('Downstream model ranking') }}
            tableClassName='min-w-[540px]'
            emptyContent={<EmptyState title={t('No data available')} />}
            columns={[
              {
                id: 'model',
                header: t('Model'),
                cell: (row) => (
                  <span className='block max-w-[200px] truncate font-mono text-xs font-medium'>
                    {row.model}
                  </span>
                ),
              },
              {
                id: 'quota',
                header: t('Consumption'),
                className: 'text-right',
                cellClassName: 'text-right whitespace-nowrap tabular-nums',
                cell: (row) => formatMoney(row.quota),
              },
              {
                id: 'share',
                header: t('Share'),
                className: 'text-right',
                cellClassName: 'text-right whitespace-nowrap tabular-nums',
                cell: (row) => formatPct(row.sharePct),
              },
              {
                id: 'requests',
                header: t('Requests'),
                className: 'text-right',
                cellClassName: 'text-right whitespace-nowrap tabular-nums',
                cell: (row) => formatCompactNumber(row.requests, locale),
              },
              {
                id: 'tokens',
                header: t('Tokens'),
                className: 'text-right',
                cellClassName: 'text-right whitespace-nowrap tabular-nums',
                cell: (row) => formatCompactNumber(row.tokens, locale),
              },
            ]}
          />
        </PanelWrapper>
      </div>
    </div>
  )
}
