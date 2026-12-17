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
import { Link } from '@tanstack/react-router'
import {
  ArrowUpRight,
  CalendarPlus,
  Clock,
  Cloud,
  Layers,
  Sparkles,
} from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { IconBadge } from '@/components/ui/icon-badge'
import { ChannelTypeLogo } from '@/features/channels/components/channel-type-badge'
import { getChannelTypeLabel } from '@/features/channels/lib/channel-utils'
import { toIntlLocale } from '@/i18n/languages'
import dayjs from '@/lib/dayjs'
import { formatNumber } from '@/lib/format'
import { formatDate } from '@/lib/time'

import type { SupplyTodaySummary } from '../../api'
import {
  AnalyticsBarChart,
  type AnalyticsBarPoint,
} from '../ui/analytics-bar-chart'
import { PanelWrapper } from '../ui/panel-wrapper'
import { StatCard, type StatCardDetail } from '../ui/stat-card'
import {
  formatPercent,
  formatYesterdayDelta,
  getAzureTierBadgeVariant,
  getAzureTierDisplayLabel,
  getAzureTierFilterValue,
} from './azure-tier-utils'

interface TodayAdditionsSectionProps {
  today: SupplyTodaySummary
}

export function TodayAdditionsSection(props: TodayAdditionsSectionProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const today = props.today

  const azureSeriesLabel = t('Azure')
  const otherSeriesLabel = t('Other types')

  const hourlyChartData = useMemo<AnalyticsBarPoint[]>(() => {
    const rows: AnalyticsBarPoint[] = []
    for (const point of today.hourly) {
      const hourLabel = dayjs(point.hour_start * 1000).format('HH:00')
      const otherCount = Math.max(0, point.added - point.azure_added)
      rows.push({
        time: hourLabel,
        series: azureSeriesLabel,
        value: point.azure_added,
      })
      rows.push({
        time: hourLabel,
        series: otherSeriesLabel,
        value: otherCount,
      })
    }
    return rows
  }, [azureSeriesLabel, otherSeriesLabel, today.hourly])

  const hasHourlyActivity = today.total > 0
  const todayDateLabel =
    today.day_start > 0 ? formatDate(today.day_start) : formatDate(Date.now() / 1000)

  const todayShareAzure = formatPercent(today.azure_total, today.total)
  const topType = today.by_type[0]
  const topTypeName = topType ? t(getChannelTypeLabel(topType.type)) : '—'

  const todaySummaryDetails: StatCardDetail[] = [
    {
      label: t('Enabled'),
      value: formatNumber(today.enabled, locale),
      tone: today.enabled > 0 ? 'success' : 'muted',
    },
    {
      label: t('Pending group'),
      value: formatNumber(today.staging, locale),
      tone: today.staging > 0 ? 'warning' : 'muted',
    },
  ]

  const todayAzureDetails: StatCardDetail[] = [
    {
      label: t('PTU channels'),
      value: formatNumber(today.azure_ptu, locale),
      tone: today.azure_ptu > 0 ? 'success' : 'muted',
    },
    {
      label: t('Unprobed'),
      value: formatNumber(today.azure_unprobed, locale),
      tone: today.azure_unprobed > 0 ? 'warning' : 'muted',
    },
  ]

  const probedTodayTiers = today.azure_tiers.filter(
    (tier) => tier.tier !== 'unprobed'
  )
  const topTodayTier = probedTodayTiers[0] ?? today.azure_tiers[0]
  const secondTodayTier = probedTodayTiers[1] ?? today.azure_tiers[1]

  const topTierDisplay = topTodayTier
    ? `${getAzureTierDisplayLabel(topTodayTier.tier, t)} × ${formatNumber(topTodayTier.total, locale)}`
    : '—'

  const tierHighlightDetails: StatCardDetail[] = [
    {
      label: t('Probed today'),
      value: `${formatNumber(today.azure_probed, locale)} / ${formatNumber(today.azure_total, locale)}`,
      tone: today.azure_probed > 0 ? 'success' : 'muted',
    },
    {
      label: secondTodayTier
        ? getAzureTierDisplayLabel(secondTodayTier.tier, t)
        : t('Azure enabled'),
      value: secondTodayTier
        ? formatNumber(secondTodayTier.total, locale)
        : formatNumber(today.azure_enabled, locale),
      tone: 'default',
    },
  ]

  const typeSpreadDetails: StatCardDetail[] = [
    {
      label: t('Top type'),
      value: topType
        ? `${topTypeName} (${formatNumber(topType.total, locale)})`
        : '—',
      tone: 'default',
    },
    {
      label: t('Auto-disabled'),
      value: formatNumber(today.auto_disabled, locale),
      tone: today.auto_disabled > 0 ? 'destructive' : 'muted',
    },
  ]

  const maxTypeToday = Math.max(1, ...today.by_type.map((item) => item.total))
  const maxTierToday = Math.max(
    1,
    ...today.azure_tiers.map((item) => item.total)
  )

  return (
    <section
      className='space-y-3'
      aria-label={t("Today's new channels overview")}
    >
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='flex flex-wrap items-center gap-2'>
          <h3 className='text-sm font-semibold'>
            {t("Today's new channels")}
          </h3>
          <StatusBadge
            label={todayDateLabel}
            variant='neutral'
            size='sm'
            copyable={false}
            showDot={false}
          />
        </div>
        <Button
          variant='outline'
          size='sm'
          className='h-7 gap-1 text-xs'
          render={<Link to='/channels' />}
        >
          <span>{t('View channels')}</span>
          <ArrowUpRight className='size-3.5' aria-hidden='true' />
        </Button>
      </div>

      {/* Today KPI Row */}
      <div className='grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4'>
        <div className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t('Added today')}
            value={`+${formatNumber(today.total, locale)}`}
            description={formatYesterdayDelta(
              today.total,
              today.yesterday_total,
              locale,
              t
            )}
            icon={CalendarPlus}
            tone='accent-1'
            iconTone='success'
            details={todaySummaryDetails}
          />
        </div>

        <div className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t('Azure added today')}
            value={`+${formatNumber(today.azure_total, locale)}`}
            description={
              today.total > 0
                ? t('{{pct}}% of today · {{delta}}', {
                    pct: formatNumber(todayShareAzure, locale),
                    delta: formatYesterdayDelta(
                      today.azure_total,
                      today.azure_yesterday_total,
                      locale,
                      t
                    ),
                  })
                : formatYesterdayDelta(
                    today.azure_total,
                    today.azure_yesterday_total,
                    locale,
                    t
                  )
            }
            icon={Cloud}
            tone='accent-3'
            iconTone='info'
            details={todayAzureDetails}
          />
        </div>

        <div className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t("Today's leading Azure tier")}
            value={topTierDisplay}
            description={
              today.azure_tiers.length > 0
                ? t('{{count}} Azure tier buckets added today', {
                    count: formatNumber(today.azure_tiers.length, locale),
                  })
                : t('No Azure channels added today')
            }
            icon={Sparkles}
            tone='accent-2'
            iconTone='chart-2'
            details={tierHighlightDetails}
          />
        </div>

        <div className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t('Types added today')}
            value={formatNumber(today.by_type.length, locale)}
            description={t('Distinct channel types created today')}
            icon={Layers}
            tone='accent-1'
            iconTone='chart-1'
            details={typeSpreadDetails}
          />
        </div>
      </div>

      {/* Today Type + Azure Tier Breakdown */}
      <div className='grid grid-cols-1 gap-4 xl:grid-cols-2'>
        <PanelWrapper
          title={
            <span className='flex items-center gap-2'>
              <IconBadge tone='chart-1' size='sm'>
                <Layers />
              </IconBadge>
              <span>{t("Today's additions by channel type")}</span>
            </span>
          }
          description={t(
            'Distribution of channels added today across channel types and statuses'
          )}
          empty={today.by_type.length === 0}
          emptyMessage={t('No channels added today')}
          height='h-44'
        >
          <div className='space-y-3'>
            {today.by_type.map((item) => {
              const label = t(getChannelTypeLabel(item.type))
              const sharePct = formatPercent(item.total, today.total)
              const widthPct = Math.max(
                4,
                Math.round((item.total / maxTypeToday) * 100)
              )
              const enabledWidthPct = formatPercent(item.enabled, item.total)
              return (
                <div key={item.type} className='space-y-1.5'>
                  <div className='flex flex-wrap items-center justify-between gap-2 text-xs'>
                    <Link
                      to='/channels'
                      search={{ type: [String(item.type)] }}
                      className='hover:text-primary inline-flex items-center gap-1.5 font-medium transition-colors'
                    >
                      <ChannelTypeLogo type={item.type} size={16} />
                      <span>{label}</span>
                      <ArrowUpRight
                        className='text-muted-foreground size-3'
                        aria-hidden='true'
                      />
                    </Link>
                    <div className='flex items-center gap-2 tabular-nums'>
                      <span className='text-muted-foreground'>
                        {formatNumber(sharePct, locale)}%
                      </span>
                      <span className='font-mono font-semibold'>
                        +{formatNumber(item.total, locale)}
                      </span>
                    </div>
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
                  <div className='text-muted-foreground flex flex-wrap gap-x-3 gap-y-0.5 text-[11px] tabular-nums'>
                    <span className='text-success'>
                      {t('Enabled')}: {formatNumber(item.enabled, locale)}
                    </span>
                    {item.staging > 0 && (
                      <span className='text-warning'>
                        {t('Pending group')}:{' '}
                        {formatNumber(item.staging, locale)}
                      </span>
                    )}
                    {item.auto_disabled > 0 && (
                      <span className='text-destructive'>
                        {t('Auto-disabled')}:{' '}
                        {formatNumber(item.auto_disabled, locale)}
                      </span>
                    )}
                    {item.manually_disabled > 0 && (
                      <span>
                        {t('Manually disabled')}:{' '}
                        {formatNumber(item.manually_disabled, locale)}
                      </span>
                    )}
                    {item.dead > 0 && (
                      <span>
                        {t('Dead / settled')}: {formatNumber(item.dead, locale)}
                      </span>
                    )}
                  </div>
                </div>
              )
            })}
          </div>
        </PanelWrapper>

        <PanelWrapper
          title={
            <span className='flex items-center gap-2'>
              <IconBadge tone='info' size='sm'>
                <Cloud />
              </IconBadge>
              <span>{t("Today's new Azure channels by tier")}</span>
            </span>
          }
          description={t(
            'Probed tier and PTU breakdown for Azure channels created today'
          )}
          empty={today.azure_tiers.length === 0}
          emptyMessage={t('No Azure channels added today')}
          height='h-44'
        >
          <div className='space-y-3'>
            {today.azure_tiers.map((tier) => {
              const tierLabel = getAzureTierDisplayLabel(tier.tier, t)
              const tierVariant = getAzureTierBadgeVariant(tier.tier)
              const tierFilter = getAzureTierFilterValue(tier.tier)
              const sharePct = formatPercent(tier.total, today.azure_total)
              const widthPct = Math.max(
                4,
                Math.round((tier.total / maxTierToday) * 100)
              )
              const enabledWidthPct = formatPercent(tier.enabled, tier.total)

              const badge = (
                <StatusBadge
                  label={tierLabel}
                  variant={tierVariant}
                  copyable={false}
                />
              )

              return (
                <div key={tier.tier} className='space-y-1.5'>
                  <div className='flex flex-wrap items-center justify-between gap-2 text-xs'>
                    <div className='flex items-center gap-2'>
                      {tierFilter ? (
                        <Link
                          to='/channels'
                          search={{ type: ['3'], azure_tier: [tierFilter] }}
                          className='inline-flex items-center gap-1 hover:opacity-85'
                        >
                          {badge}
                          <ArrowUpRight
                            className='text-muted-foreground size-3'
                            aria-hidden='true'
                          />
                        </Link>
                      ) : (
                        badge
                      )}
                      <span className='text-muted-foreground text-[11px] tabular-nums'>
                        {t('Enabled')}: {formatNumber(tier.enabled, locale)}
                        {tier.staging > 0
                          ? ` · ${t('Pending group')}: ${formatNumber(tier.staging, locale)}`
                          : ''}
                        {tier.auto_disabled > 0
                          ? ` · ${t('Auto-disabled')}: ${formatNumber(tier.auto_disabled, locale)}`
                          : ''}
                        {tier.dead > 0
                          ? ` · ${t('Dead / settled')}: ${formatNumber(tier.dead, locale)}`
                          : ''}
                      </span>
                    </div>
                    <div className='flex items-center gap-2 tabular-nums'>
                      <span className='text-muted-foreground'>
                        {formatNumber(sharePct, locale)}%
                      </span>
                      <span className='font-mono font-semibold'>
                        +{formatNumber(tier.total, locale)}
                      </span>
                    </div>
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
      </div>

      {/* Today Hourly Additions Trend */}
      <AnalyticsBarChart
        title={
          <span className='flex items-center gap-2'>
            <IconBadge tone='chart-3' size='sm'>
              <Clock />
            </IconBadge>
            <span>{t("Today's hourly channel additions")}</span>
          </span>
        }
        description={t(
          'Hourly breakdown of Azure and other channel types added today'
        )}
        data={hourlyChartData}
        seriesOrder={[azureSeriesLabel, otherSeriesLabel]}
        colors={['#3b82f6', '#10b981']}
        stacked
        empty={!hasHourlyActivity}
        emptyMessage={t('No channels added today')}
        heightClassName='h-52'
      />
    </section>
  )
}
