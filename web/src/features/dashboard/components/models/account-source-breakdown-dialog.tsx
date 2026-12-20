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
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { EmptyState } from '@/components/empty-state'
import { Badge } from '@/components/ui/badge'

import type { ChannelAccountSourceGroup } from '../../api'

export function AccountSourceBreakdownDialog(props: {
  group?: ChannelAccountSourceGroup
  onClose: () => void
  money: (value: number) => string
  recentAvailable: boolean
  showRecent: boolean
  period: boolean
  periodAvailable: boolean
}) {
  const { t } = useTranslation()
  const members = props.group?.members ?? []
  const accountLabel =
    props.group?.display_name || props.group?.username || t('Unknown')

  let totalText = props.money(props.group?.quota ?? 0)
  if (props.period) {
    totalText = props.periodAvailable
      ? props.money(props.group?.period_quota ?? 0)
      : '—'
  }

  return (
    <Dialog
      open={Boolean(props.group)}
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
      title={t('Account & sub-account breakdown')}
      description={
        props.group
          ? `${accountLabel} (${props.group.username} · ID ${props.group.user_id}) · ${props.group.source}`
          : ''
      }
      contentClassName='sm:max-w-3xl'
      bodyClassName='space-y-4'
    >
      <StaticDataTable
        data={members}
        getRowKey={(row) => row.user_id}
        tableProps={{ 'aria-label': t('Account & sub-account breakdown') }}
        tableClassName='min-w-[540px]'
        emptyContent={<EmptyState title={t('No data available')} />}
        columns={[
          {
            id: 'account',
            header: t('Account'),
            cell: (row) => (
              <div className='max-w-xs break-all'>
                <div className='flex flex-wrap items-center gap-1.5'>
                  <span className='font-medium'>
                    {row.display_name || row.username || t('Unknown')}
                  </span>
                  <Badge
                    variant={row.is_sub_account ? 'secondary' : 'outline'}
                    className='text-[11px] font-normal'
                  >
                    {row.is_sub_account ? t('Sub-account') : t('Main account')}
                  </Badge>
                </div>
                <p className='text-muted-foreground text-xs'>
                  {row.username} · ID {row.user_id}
                </p>
              </div>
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
                  cell: (row: (typeof members)[number]) =>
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
                  cell: (row: (typeof members)[number]) =>
                    props.recentAvailable ? props.money(row.recent_quota) : '—',
                },
              ]
            : []),
        ]}
      />
      <div className='flex flex-wrap items-center justify-between gap-2 text-sm font-medium'>
        <span>
          {t('Channels')}: {props.group?.channel_count ?? 0}
        </span>
        <span className='tabular-nums'>
          {t('Total')}: {totalText}
        </span>
      </div>
    </Dialog>
  )
}
