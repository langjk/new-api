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
import { ArrowUpRight, Layers } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { IconBadge } from '@/components/ui/icon-badge'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { ChannelTypeLogo } from '@/features/channels/components/channel-type-badge'
import { getChannelTypeLabel } from '@/features/channels/lib/channel-utils'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import type { SupplyChannelTypeStat, SupplySourceStat } from '../../api'
import { PanelWrapper } from '../ui/panel-wrapper'
import { formatPercent } from './azure-tier-utils'

interface ChannelTypeInventoryPanelProps {
  byType: SupplyChannelTypeStat[]
  bySource: SupplySourceStat[]
  totalChannels: number
  days: number
  formatMoney: (quota: number) => string
}

type InventoryTab = 'type' | 'source'

export function ChannelTypeInventoryPanel(
  props: ChannelTypeInventoryPanelProps
) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [view, setView] = useState<InventoryTab>('type')
  const [onlyAddedToday, setOnlyAddedToday] = useState(false)

  const filteredTypes = useMemo(() => {
    if (!onlyAddedToday) return props.byType
    return props.byType.filter((row) => row.added_today > 0)
  }, [onlyAddedToday, props.byType])

  const filteredSources = useMemo(() => {
    if (!onlyAddedToday) return props.bySource
    return props.bySource.filter((row) => row.added_today > 0)
  }, [onlyAddedToday, props.bySource])

  const isEmpty =
    view === 'type' ? filteredTypes.length === 0 : filteredSources.length === 0

  const windowAddedHeader = t('{{days}}d added', {
    days: formatNumber(props.days, locale),
  })

  return (
    <PanelWrapper
      title={
        <span className='flex items-center gap-2'>
          <IconBadge tone='chart-2' size='sm'>
            <Layers />
          </IconBadge>
          <span>{t('Fine-grained channel inventory')}</span>
        </span>
      }
      description={t(
        'Today additions, window additions, status breakdown, and consumption by channel type or source'
      )}
      headerActions={
        <div className='flex flex-wrap items-center gap-2'>
          <Button
            variant={onlyAddedToday ? 'secondary' : 'outline'}
            size='sm'
            className='h-7 text-xs'
            aria-pressed={onlyAddedToday}
            onClick={() => setOnlyAddedToday((prev) => !prev)}
          >
            {t('Added today only')}
          </Button>
          <Tabs
            value={view}
            onValueChange={(next) => setView(next as InventoryTab)}
          >
            <TabsList className='h-7'>
              <TabsTrigger value='type' className='h-6 px-2.5 text-xs'>
                {t('By type')}
              </TabsTrigger>
              <TabsTrigger value='source' className='h-6 px-2.5 text-xs'>
                {t('By source')}
              </TabsTrigger>
            </TabsList>
          </Tabs>
        </div>
      }
      empty={isEmpty}
      emptyMessage={
        onlyAddedToday ? t('No channels added today') : t('No channels found')
      }
      height='h-40'
    >
      {view === 'type' ? (
        <StaticDataTable
          data={filteredTypes}
          getRowKey={(row) => String(row.type)}
          tableProps={{ 'aria-label': t('Fine-grained channel inventory') }}
          tableClassName='min-w-[920px]'
          emptyContent={<EmptyState title={t('No data available')} />}
          columns={[
            {
              id: 'type',
              header: t('Channel type'),
              cell: (row) => (
                <Link
                  to='/channels'
                  search={{ type: [String(row.type)] }}
                  className='hover:text-primary inline-flex items-center gap-2 font-medium transition-colors'
                >
                  <ChannelTypeLogo type={row.type} size={16} />
                  <span className='text-xs'>
                    {t(getChannelTypeLabel(row.type))}
                  </span>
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
              cell: (row) => (
                <span>
                  {formatNumber(row.total, locale)}
                  <span className='text-muted-foreground ml-1 text-[11px] font-normal'>
                    ({formatNumber(formatPercent(row.total, props.totalChannels), locale)}%)
                  </span>
                </span>
              ),
            },
            {
              id: 'enabled',
              header: t('Enabled'),
              className: 'text-right',
              cellClassName: 'text-right text-success font-medium tabular-nums',
              cell: (row) => (
                <span>
                  {formatNumber(row.enabled, locale)}
                  <span className='text-muted-foreground ml-1 text-[11px] font-normal'>
                    ({formatNumber(formatPercent(row.enabled, row.total), locale)}%)
                  </span>
                </span>
              ),
            },
            {
              id: 'staging',
              header: t('Pending group'),
              className: 'text-right',
              cellClassName: 'text-right text-warning tabular-nums',
              cell: (row) => formatNumber(row.staging, locale),
            },
            {
              id: 'auto_disabled',
              header: t('Auto-disabled'),
              className: 'text-right',
              cellClassName: 'text-right text-destructive tabular-nums',
              cell: (row) => formatNumber(row.auto_disabled, locale),
            },
            {
              id: 'manually_disabled',
              header: t('Manually disabled'),
              className: 'text-right',
              cellClassName: 'text-muted-foreground text-right tabular-nums',
              cell: (row) => formatNumber(row.manually_disabled, locale),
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
              cell: (row) => props.formatMoney(row.used_quota),
            },
          ]}
        />
      ) : (
        <StaticDataTable
          data={filteredSources}
          getRowKey={(row) => row.source}
          tableProps={{ 'aria-label': t('Inventory by channel source') }}
          tableClassName='min-w-[920px]'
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
              cellClassName: 'text-right text-success font-medium tabular-nums',
              cell: (row) => formatNumber(row.enabled, locale),
            },
            {
              id: 'staging',
              header: t('Pending group'),
              className: 'text-right',
              cellClassName: 'text-right text-warning tabular-nums',
              cell: (row) => formatNumber(row.staging, locale),
            },
            {
              id: 'auto_disabled',
              header: t('Auto-disabled'),
              className: 'text-right',
              cellClassName: 'text-right text-destructive tabular-nums',
              cell: (row) => formatNumber(row.auto_disabled, locale),
            },
            {
              id: 'manually_disabled',
              header: t('Manually disabled'),
              className: 'text-right',
              cellClassName: 'text-muted-foreground text-right tabular-nums',
              cell: (row) => formatNumber(row.manually_disabled, locale),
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
              cell: (row) => props.formatMoney(row.used_quota),
            },
          ]}
        />
      )}
    </PanelWrapper>
  )
}
