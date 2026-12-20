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
import { ArrowUpRight, Sparkles } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { StatusBadge } from '@/components/status-badge'
import { IconBadge } from '@/components/ui/icon-badge'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import type { SupplyAzureTierStat } from '../../api'
import { PanelWrapper } from '../ui/panel-wrapper'
import {
  formatPercent,
  getAzureTierBadgeVariant,
  getAzureTierDisplayLabel,
  getOpenAITierFilterValue,
} from './azure-tier-utils'

interface OpenAIBreakdownSectionProps {
  openaiTiers: SupplyAzureTierStat[]
  todayOpenAITiers: SupplyAzureTierStat[]
  openaiTotal: number
  openaiProbed: number
  todayOpenAITotal: number
  todayOpenAIProbed: number
  days: number
}

export function OpenAIBreakdownSection(props: OpenAIBreakdownSectionProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)

  const maxTierTotal = Math.max(
    1,
    ...props.openaiTiers.map((tier) => tier.total)
  )
  const maxTodayTierTotal = Math.max(
    1,
    ...props.todayOpenAITiers.map((tier) => tier.total)
  )

  return (
    <div className='grid grid-cols-1 gap-4 xl:grid-cols-2'>
      <PanelWrapper
        title={
          <span className='flex items-center gap-2'>
            <IconBadge tone='success' size='sm'>
              <Sparkles />
            </IconBadge>
            <span>{t('OpenAI tier distribution')}</span>
          </span>
        }
        description={t(
          'OpenAI probed {{probed}} / {{total}} · All OpenAI tiers with today additions, window additions, and status breakdown',
          {
            probed: formatNumber(props.openaiProbed, locale),
            total: formatNumber(props.openaiTotal, locale),
          }
        )}
        empty={props.openaiTiers.length === 0}
        emptyMessage={t('No OpenAI channels available')}
        height='h-48'
      >
        <div className='space-y-3'>
          {props.openaiTiers.map((tier) => {
            const widthPct = Math.max(
              4,
              Math.round((tier.total / maxTierTotal) * 100)
            )
            const enabledWidthPct = formatPercent(tier.enabled, tier.total)
            const tierLabel = getAzureTierDisplayLabel(tier.tier, t)
            const tierVariant = getAzureTierBadgeVariant(tier.tier)
            const tierFilter = getOpenAITierFilterValue(tier.tier)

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
                  <div className='flex flex-wrap items-center gap-2'>
                    {tierFilter ? (
                      <Link
                        to='/channels'
                        search={{ type: ['1'], openai_tier: [tierFilter] }}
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
                    {tier.added_today > 0 && (
                      <span className='text-emerald-600 dark:text-emerald-400'>
                        {t('Today')} +{formatNumber(tier.added_today, locale)}
                      </span>
                    )}
                    {tier.added_in_window > 0 && (
                      <span className='text-muted-foreground'>
                        {t('{{days}}d', {
                          days: formatNumber(props.days, locale),
                        })}{' '}
                        +{formatNumber(tier.added_in_window, locale)}
                      </span>
                    )}
                    <span className='font-mono font-semibold'>
                      {formatNumber(tier.total, locale)}
                    </span>
                  </div>
                </div>
                <div className='bg-muted/60 h-2 w-full overflow-hidden rounded-full'>
                  <div
                    className='bg-emerald-500/25 h-full overflow-hidden rounded-full'
                    style={{ width: `${widthPct}%` }}
                  >
                    <div
                      className='h-full rounded-full bg-emerald-500'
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
            <IconBadge tone='success' size='sm'>
              <Sparkles />
            </IconBadge>
            <span>{t("Today's new OpenAI channels by tier")}</span>
          </span>
        }
        description={t(
          'Probed today {{probed}} / {{total}} · Probed tier breakdown for OpenAI channels created today',
          {
            probed: formatNumber(props.todayOpenAIProbed, locale),
            total: formatNumber(props.todayOpenAITotal, locale),
          }
        )}
        empty={props.todayOpenAITiers.length === 0}
        emptyMessage={t('No OpenAI channels added today')}
        height='h-48'
      >
        <div className='space-y-3'>
          {props.todayOpenAITiers.map((tier) => {
            const widthPct = Math.max(
              4,
              Math.round((tier.total / maxTodayTierTotal) * 100)
            )
            const enabledWidthPct = formatPercent(tier.enabled, tier.total)
            const sharePct = formatPercent(tier.total, props.todayOpenAITotal)
            const tierLabel = getAzureTierDisplayLabel(tier.tier, t)
            const tierVariant = getAzureTierBadgeVariant(tier.tier)
            const tierFilter = getOpenAITierFilterValue(tier.tier)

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
                        search={{ type: ['1'], openai_tier: [tierFilter] }}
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
                    className='bg-emerald-500/25 h-full overflow-hidden rounded-full'
                    style={{ width: `${widthPct}%` }}
                  >
                    <div
                      className='h-full rounded-full bg-emerald-500'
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
  )
}
