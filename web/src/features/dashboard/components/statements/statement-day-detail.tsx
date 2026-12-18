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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { EmptyState } from '@/components/empty-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'

import type {
  DailyStatementDay,
  DailyStatementDayStatus,
  DailyStatementUserRow,
} from '../../api'
import { InfoTooltip } from '../ui/dashboard-guide'

function formatShare(
  part: number,
  total: number,
  locale: string | undefined
): string {
  if (total <= 0 || part <= 0) return '0%'
  return new Intl.NumberFormat(locale, {
    style: 'percent',
    maximumFractionDigits: 1,
  }).format(part / total)
}

function getStatusBadgeProps(status: DailyStatementDayStatus): {
  labelKey: string
  variant: 'default' | 'secondary' | 'warning' | 'outline'
} {
  switch (status) {
    case 'settled':
      return { labelKey: 'Statement finalized', variant: 'default' }
    case 'live':
      return { labelKey: 'In progress', variant: 'warning' }
    case 'pending':
      return { labelKey: 'Pending settlement', variant: 'secondary' }
    case 'future':
      return { labelKey: 'Upcoming', variant: 'outline' }
    default:
      return { labelKey: 'No data', variant: 'outline' }
  }
}

export function StatementDayDetail(props: {
  day: DailyStatementDay
  locale: string | undefined
  money: (quota: number) => string
}) {
  const { t } = useTranslation()
  const [selectedAccount, setSelectedAccount] =
    useState<DailyStatementUserRow | null>(null)

  const badge = getStatusBadgeProps(props.day.status)
  let subtitle = t('Beijing time (UTC+8) 00:00–23:59')
  if (props.day.status === 'settled' && props.day.settled_at > 0) {
    const settledTime = new Date(props.day.settled_at * 1000).toLocaleString(
      props.locale
    )
    subtitle = `${t('Settled at')}: ${settledTime}`
  } else if (props.day.status === 'live') {
    subtitle = t('Live progress for today; automatically settled at 00:05 UTC+8')
  }

  let accountParentSuffix = ''
  if (selectedAccount?.parent_id) {
    const relation = selectedAccount.parent_username
      ? t('Sub-account of {{username}} (ID: {{id}})', {
          username: selectedAccount.parent_username,
          id: selectedAccount.parent_id,
        })
      : t('Sub-account of ID {{id}}', { id: selectedAccount.parent_id })
    accountParentSuffix = ` · ${relation}`
  }

  return (
    <Card>
      <CardHeader className='flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between'>
        <div className='space-y-1'>
          <div className='flex flex-wrap items-center gap-2'>
            <CardTitle className='font-mono text-base'>
              {props.day.date}
            </CardTitle>
            <Badge variant={badge.variant}>{t(badge.labelKey)}</Badge>
          </div>
          <CardDescription>{subtitle}</CardDescription>
        </div>
        <div className='text-left sm:text-right'>
          <p className='text-muted-foreground text-xs'>{t('Daily total')}</p>
          <p className='font-mono text-xl font-semibold tabular-nums'>
            {props.money(props.day.quota)}
          </p>
        </div>
      </CardHeader>

      <CardContent className='space-y-6'>
        <div className='grid gap-6 lg:grid-cols-2'>
          <section className='space-y-2'>
            <h3 className='flex items-center gap-1.5 text-sm font-medium'>
              <span>{t('Consumption by channel source')}</span>
              <InfoTooltip
                label={t('Consumption by channel source')}
                content={t(
                  'Grouped by upstream provider type and endpoint (such as gpt-openai, claude-azure, gemini-google-vertex).'
                )}
              />
            </h3>
            <StaticDataTable
              data={props.day.sources}
              getRowKey={(row) => row.source}
              tableProps={{
                'aria-label': t('Consumption by channel source'),
              }}
              emptyContent={<EmptyState title={t('No data available')} />}
              columns={[
                {
                  id: 'source',
                  header: t('Channel source'),
                  cell: (row) => (
                    <span className='font-medium break-all'>{row.source}</span>
                  ),
                },
                {
                  id: 'quota',
                  header: t('Daily consumption'),
                  className: 'text-right',
                  cellClassName: 'text-right whitespace-nowrap tabular-nums',
                  cell: (row) => props.money(row.quota),
                },
                {
                  id: 'share',
                  header: t('Share'),
                  className: 'text-right',
                  cellClassName:
                    'text-muted-foreground text-right whitespace-nowrap tabular-nums',
                  cell: (row) =>
                    formatShare(row.quota, props.day.quota, props.locale),
                },
              ]}
            />
          </section>

          <section className='space-y-2'>
            <h3 className='flex items-center gap-1.5 text-sm font-medium'>
              <span>{t('Downstream consumption')}</span>
              <InfoTooltip
                label={t('Downstream consumption')}
                content={t(
                  'Consumption attributed to each downstream site on this day. Unattributed amounts reflect synchronization differences or legacy balances.'
                )}
              />
            </h3>
            <StaticDataTable
              data={props.day.downstreams}
              getRowKey={(row) => row.downstream}
              tableProps={{ 'aria-label': t('Downstream consumption') }}
              emptyContent={<EmptyState title={t('No data available')} />}
              columns={[
                {
                  id: 'downstream',
                  header: t('Downstream'),
                  cell: (row) => (
                    <span className='font-medium break-all'>
                      {row.downstream === '__unattributed__'
                        ? t('Unattributed / synchronization difference')
                        : row.downstream}
                    </span>
                  ),
                },
                {
                  id: 'quota',
                  header: t('Daily consumption'),
                  className: 'text-right',
                  cellClassName: 'text-right whitespace-nowrap tabular-nums',
                  cell: (row) => props.money(row.quota),
                },
                {
                  id: 'share',
                  header: t('Share'),
                  className: 'text-right',
                  cellClassName:
                    'text-muted-foreground text-right whitespace-nowrap tabular-nums',
                  cell: (row) =>
                    formatShare(row.quota, props.day.quota, props.locale),
                },
              ]}
            />
          </section>
        </div>

        <section className='space-y-2'>
          <h3 className='text-sm font-medium'>{t('Consumption by user')}</h3>
          <StaticDataTable
            data={props.day.users}
            getRowKey={(row) => row.user_id}
            tableProps={{ 'aria-label': t('Consumption by user') }}
            tableClassName='min-w-[540px]'
            emptyContent={<EmptyState title={t('No data available')} />}
            columns={[
              {
                id: 'user',
                header: t('User'),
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
                  const label =
                    row.display_name || row.username || t('Unknown')
                  return (
                    <div className='max-w-xs break-all'>
                      <Button
                        variant='link'
                        className='h-auto max-w-full justify-start p-0 text-left whitespace-normal'
                        onClick={() => setSelectedAccount(row)}
                      >
                        {label}
                      </Button>
                      <p className='text-muted-foreground text-xs'>
                        {row.username} · ID {row.user_id}
                        {parentRelation ? ` · ${parentRelation}` : null}
                      </p>
                    </div>
                  )
                },
              },
              {
                id: 'sources',
                header: t('Channel source'),
                cell: (row) => (
                  <div className='flex flex-wrap gap-1'>
                    {row.sources.map((src) => (
                      <Badge
                        key={src.source}
                        variant='outline'
                        className='font-normal'
                      >
                        {src.source}
                      </Badge>
                    ))}
                  </div>
                ),
              },
              {
                id: 'quota',
                header: t('Daily consumption'),
                className: 'text-right',
                cellClassName:
                  'text-right font-medium whitespace-nowrap tabular-nums',
                cell: (row) => props.money(row.quota),
              },
              {
                id: 'share',
                header: t('Share'),
                className: 'text-right',
                cellClassName:
                  'text-muted-foreground text-right whitespace-nowrap tabular-nums',
                cell: (row) =>
                  formatShare(row.quota, props.day.quota, props.locale),
              },
            ]}
          />
        </section>
      </CardContent>

      <Dialog
        open={Boolean(selectedAccount)}
        onOpenChange={(open) => {
          if (!open) setSelectedAccount(null)
        }}
        title={`${props.day.date} · ${t('Downstream consumption')}`}
        description={`${selectedAccount?.display_name || selectedAccount?.username || ''} · ID ${selectedAccount?.user_id ?? ''}${accountParentSuffix}`}
        contentClassName='sm:max-w-2xl'
        bodyClassName='space-y-4'
      >
        <StaticDataTable
          data={selectedAccount?.downstreams ?? []}
          getRowKey={(row) => row.downstream}
          tableProps={{ 'aria-label': t('Downstream consumption') }}
          emptyContent={<EmptyState title={t('No data available')} />}
          columns={[
            {
              id: 'downstream',
              header: t('Downstream'),
              cell: (row) => (
                <span className='break-all'>
                  {row.downstream === '__unattributed__'
                    ? t('Unattributed / synchronization difference')
                    : row.downstream}
                </span>
              ),
            },
            {
              id: 'quota',
              header: t('Daily consumption'),
              className: 'text-right',
              cellClassName: 'text-right whitespace-nowrap tabular-nums',
              cell: (row) => props.money(row.quota),
            },
          ]}
        />
        <p className='text-right text-sm font-medium tabular-nums'>
          {t('Daily total')}: {props.money(selectedAccount?.quota ?? 0)}
        </p>
      </Dialog>
    </Card>
  )
}
