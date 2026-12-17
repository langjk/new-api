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
import { ArrowUpRight, Cloud, Globe } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { StatusBadge } from '@/components/status-badge'
import { IconBadge } from '@/components/ui/icon-badge'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import type { SupplyAzureRegionStat, SupplyAzureTierStat } from '../../api'
import { PanelWrapper } from '../ui/panel-wrapper'
import {
  formatPercent,
  getAzureTierBadgeVariant,
  getAzureTierDisplayLabel,
  getAzureTierFilterValue,
} from './azure-tier-utils'

interface AzureBreakdownSectionProps {
  azureTiers: SupplyAzureTierStat[]
  azureRegions: SupplyAzureRegionStat[]
  days: number
}

export function AzureBreakdownSection(props: AzureBreakdownSectionProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)

  const maxTierTotal = Math.max(
    1,
    ...props.azureTiers.map((tier) => tier.total)
  )
  const windowAddedHeader = t('{{days}}d added', {
    days: formatNumber(props.days, locale),
  })

  return (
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
          'All Azure tiers with today additions, window additions, and status breakdown'
        )}
        empty={props.azureTiers.length === 0}
        emptyMessage={t('No Azure channels available')}
        height='h-48'
      >
        <div className='space-y-3'>
          {props.azureTiers.map((tier) => {
            const widthPct = Math.max(
              4,
              Math.round((tier.total / maxTierTotal) * 100)
            )
            const enabledWidthPct = formatPercent(tier.enabled, tier.total)
            const tierLabel = getAzureTierDisplayLabel(tier.tier, t)
            const tierVariant = getAzureTierBadgeVariant(tier.tier)
            const tierFilter = getAzureTierFilterValue(tier.tier)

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
                    {tier.added_today > 0 && (
                      <StatusBadge
                        label={t('Today +{{count}}', {
                          count: formatNumber(tier.added_today, locale),
                        })}
                        variant='success'
                        size='sm'
                        copyable={false}
                        showDot={false}
                      />
                    )}
                    {tier.added_in_window > 0 && (
                      <span className='text-muted-foreground text-[11px] tabular-nums'>
                        {t('{{days}}d +{{count}}', {
                          days: formatNumber(props.days, locale),
                          count: formatNumber(tier.added_in_window, locale),
                        })}
                      </span>
                    )}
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
                <div className='text-muted-foreground flex flex-wrap gap-x-3 gap-y-0.5 text-[11px] tabular-nums'>
                  <span className='text-success'>
                    {t('Enabled')}: {formatNumber(tier.enabled, locale)}
                  </span>
                  {tier.staging > 0 && (
                    <span className='text-warning'>
                      {t('Pending group')}: {formatNumber(tier.staging, locale)}
                    </span>
                  )}
                  {tier.auto_disabled > 0 && (
                    <span className='text-destructive'>
                      {t('Auto-disabled')}:{' '}
                      {formatNumber(tier.auto_disabled, locale)}
                    </span>
                  )}
                  {tier.manually_disabled > 0 && (
                    <span>
                      {t('Manually disabled')}:{' '}
                      {formatNumber(tier.manually_disabled, locale)}
                    </span>
                  )}
                  <span>
                    {t('Dead / settled')}: {formatNumber(tier.dead, locale)}
                  </span>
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
        empty={props.azureRegions.length === 0}
        emptyMessage={t('No Azure region metadata available')}
        height='h-48'
      >
        <StaticDataTable
          data={props.azureRegions}
          getRowKey={(row) => row.region}
          tableProps={{ 'aria-label': t('Azure region distribution') }}
          tableClassName='min-w-[460px]'
          emptyContent={<EmptyState title={t('No data available')} />}
          columns={[
            {
              id: 'region',
              header: t('Region'),
              cell: (row) => (
                <Link
                  to='/channels'
                  search={{ type: ['3'], azure_region: [row.region] }}
                  className='hover:text-primary inline-flex items-center gap-1 font-mono text-xs font-medium transition-colors'
                >
                  <span>{row.region}</span>
                  <ArrowUpRight
                    className='text-muted-foreground size-3'
                    aria-hidden='true'
                  />
                </Link>
              ),
            },
            {
              id: 'added_today',
              header: t('Added today'),
              className: 'text-right',
              cellClassName: 'text-right tabular-nums',
              cell: (row) =>
                row.added_today > 0 ? (
                  <StatusBadge
                    label={`+${formatNumber(row.added_today, locale)}`}
                    variant='success'
                    size='sm'
                    copyable={false}
                    showDot={false}
                  />
                ) : (
                  <span className='text-muted-foreground'>0</span>
                ),
            },
            {
              id: 'added_in_window',
              header: windowAddedHeader,
              className: 'text-right',
              cellClassName: 'text-right tabular-nums',
              cell: (row) =>
                row.added_in_window > 0
                  ? `+${formatNumber(row.added_in_window, locale)}`
                  : '0',
            },
            {
              id: 'total',
              header: t('Total'),
              className: 'text-right',
              cellClassName: 'text-right font-medium tabular-nums',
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
  )
}
