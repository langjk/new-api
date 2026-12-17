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
import { ArrowUpRight, Users } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { StatusBadge } from '@/components/status-badge'
import { IconBadge } from '@/components/ui/icon-badge'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import type { SupplyCreatorStat } from '../../api'
import { PanelWrapper } from '../ui/panel-wrapper'
import {
  getAzureTierBadgeVariant,
  getAzureTierDisplayLabel,
} from './azure-tier-utils'

interface CreatorSupplyPanelProps {
  creators: SupplyCreatorStat[]
  scope: 'all' | 'own'
  days: number
}

export function CreatorSupplyPanel(props: CreatorSupplyPanelProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)

  const title =
    props.scope === 'all'
      ? t('Channel additions & inventory by supplier')
      : t('Channel additions & inventory by account')

  const description =
    props.scope === 'all'
      ? t(
          'Top suppliers ranked by today additions, including Azure tier counts'
        )
      : t(
          'Your account and sub-accounts ranked by today additions, including Azure tier counts'
        )

  const windowAddedHeader = t('{{days}}d added', {
    days: formatNumber(props.days, locale),
  })

  return (
    <PanelWrapper
      title={
        <span className='flex items-center gap-2'>
          <IconBadge tone='chart-1' size='sm'>
            <Users />
          </IconBadge>
          <span>{title}</span>
        </span>
      }
      description={description}
      empty={props.creators.length === 0}
      emptyMessage={t('No channels found')}
      height='h-40'
    >
      <StaticDataTable
        data={props.creators}
        getRowKey={(row) => String(row.owner_id)}
        tableProps={{ 'aria-label': title }}
        tableClassName='min-w-[880px]'
        emptyContent={<EmptyState title={t('No data available')} />}
        columns={[
          {
            id: 'owner',
            header: props.scope === 'all' ? t('Supplier') : t('Account'),
            cell: (row) => {
              const displayName = row.username || t('Unassigned')
              if (!row.username) {
                return (
                  <span className='text-muted-foreground text-xs'>
                    {displayName}
                  </span>
                )
              }
              const search =
                props.scope === 'all'
                  ? { creator_parent_username: [row.username] }
                  : { creator_username: [row.username] }
              return (
                <Link
                  to='/channels'
                  search={search}
                  className='hover:text-primary inline-flex items-center gap-1 text-xs font-medium transition-colors'
                >
                  <span>{displayName}</span>
                  <ArrowUpRight
                    className='text-muted-foreground size-3'
                    aria-hidden='true'
                  />
                </Link>
              )
            },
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
            id: 'azure_added_today',
            header: t('Azure today & tiers'),
            cell: (row) => {
              if (row.azure_added_today <= 0) {
                return <span className='text-muted-foreground text-xs'>0</span>
              }
              return (
                <div className='flex flex-wrap items-center gap-1.5'>
                  <span className='font-mono text-xs font-semibold tabular-nums'>
                    +{formatNumber(row.azure_added_today, locale)}
                  </span>
                  {row.azure_tiers_today.map((tierItem) => (
                    <StatusBadge
                      key={tierItem.tier}
                      label={`${getAzureTierDisplayLabel(tierItem.tier, t)} × ${formatNumber(tierItem.count, locale)}`}
                      variant={getAzureTierBadgeVariant(tierItem.tier)}
                      size='sm'
                      copyable={false}
                      showDot={false}
                    />
                  ))}
                </div>
              )
            },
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
            id: 'dead',
            header: t('Dead / settled'),
            className: 'text-right',
            cellClassName: 'text-muted-foreground text-right tabular-nums',
            cell: (row) => formatNumber(row.dead, locale),
          },
        ]}
      />
    </PanelWrapper>
  )
}
