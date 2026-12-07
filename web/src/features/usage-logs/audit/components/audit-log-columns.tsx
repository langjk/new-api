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
import type { ColumnDef } from '@tanstack/react-table'
import { CornerDownRight } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { TruncatedCell } from '@/components/data-table'
import { StatusBadge } from '@/components/status-badge'
import dayjs from '@/lib/dayjs'

import type { AuditLog } from '../api'
import { buildAuditDetails } from '../lib/audit-details'
import {
  getAuditSeverityMeta,
  getAuditSeverityReasonLabelKey,
} from '../lib/audit-severity'
import { AuditLogDetailsDialog } from './audit-log-details-dialog'

export function useAuditLogColumns(
  accessOnly?: boolean
): ColumnDef<AuditLog>[] {
  const { t } = useTranslation()
  return useMemo(() => {
    const columns: ColumnDef<AuditLog>[] = [
      {
        accessorKey: 'created_at',
        header: t('Time'),
        size: 180,
        cell: ({ row }) => (
          <span className='font-mono tabular-nums'>
            {dayjs.unix(row.original.created_at).format('YYYY-MM-DD HH:mm:ss')}
          </span>
        ),
        meta: { label: t('Time'), mobileTitle: true },
      },
      {
        accessorKey: 'severity',
        header: t('Severity'),
        size: accessOnly ? 86 : 168,
        cell: ({ row }) => {
          const meta = getAuditSeverityMeta(
            row.original.severity,
            row.original.success
          )
          const reasonKey = getAuditSeverityReasonLabelKey(
            row.original.severity_reason
          )
          const reasonLabel = reasonKey ? t(reasonKey) : null
          if (!reasonLabel) {
            return (
              <StatusBadge
                label={t(meta.labelKey)}
                variant={meta.variant}
                copyable={false}
              />
            )
          }
          return (
            <div className='min-w-0 space-y-0.5'>
              <StatusBadge
                label={t(meta.labelKey)}
                variant={meta.variant}
                copyable={false}
              />
              <TruncatedCell
                className='text-muted-foreground'
                tooltipContent={reasonLabel}
              >
                {reasonLabel}
              </TruncatedCell>
            </div>
          )
        },
        meta: { label: t('Severity') },
      },
    ]
    if (!accessOnly) {
      columns.push(
        {
          accessorKey: 'username',
          header: t('Username'),
          size: 140,
          cell: ({ row }) => {
            const username = row.original.username
            const parentUsername = row.original.parent_username?.trim()
            if (!parentUsername) {
              return (
                <TruncatedCell className='max-w-36'>
                  {username || '—'}
                </TruncatedCell>
              )
            }
            const childLabel = username || t('Unknown')
            return (
              <div
                className='flex max-w-36 min-w-0 flex-col gap-0.5'
                title={`${parentUsername} / ${childLabel}`}
              >
                <span className='truncate text-xs font-medium'>
                  {parentUsername}
                </span>
                <div className='text-muted-foreground flex min-w-0 items-center gap-1 text-xs'>
                  <CornerDownRight
                    className='size-3 shrink-0'
                    aria-hidden='true'
                  />
                  <span className='min-w-0 truncate'>{childLabel}</span>
                </div>
              </div>
            )
          },
          meta: { label: t('Username') },
        },
        {
          id: 'event',
          header: t('Event'),
          size: 360,
          accessorFn: (entry) => {
            const detail = buildAuditDetails(entry, t)
            return [detail.summary, detail.description]
              .filter(Boolean)
              .join(' · ')
          },
          cell: ({ row, getValue }) => {
            const detail = buildAuditDetails(row.original, t)
            const operation = detail.operation
            if (!operation && !detail.description) {
              return (
                <TruncatedCell className='max-w-64'>
                  {getValue<string>()}
                </TruncatedCell>
              )
            }
            const headline = operation ? operation.headline : detail.summary
            const tooltip = operation ? operation.summary : detail.summary
            return (
              <div className='min-w-0 space-y-1'>
                <div className='flex min-w-0 items-baseline gap-1'>
                  <TruncatedCell
                    className='min-w-0 font-medium'
                    tooltipContent={tooltip}
                  >
                    {headline}
                  </TruncatedCell>
                  {operation?.identifier && (
                    <span className='shrink-0 whitespace-nowrap'>
                      {operation.identifier}
                    </span>
                  )}
                </div>
                {detail.description && (
                  <TruncatedCell
                    className='text-muted-foreground'
                    contentClassName='line-clamp-2 whitespace-normal break-words'
                    tooltipContent={detail.description}
                  >
                    {detail.description}
                  </TruncatedCell>
                )}
              </div>
            )
          },
          meta: { label: t('Event') },
        }
      )
    }
    columns.push(
      {
        accessorKey: 'ip',
        header: 'IP',
        size: 120,
        cell: ({ row }) => (
          <span className='font-mono'>{row.original.ip || '—'}</span>
        ),
        meta: { label: 'IP' },
      },
      {
        accessorKey: 'user_agent',
        header: t('Client'),
        size: 180,
        cell: ({ row }) => (
          <TruncatedCell className='max-w-48'>
            {row.original.user_agent || '—'}
          </TruncatedCell>
        ),
        meta: { label: t('Client'), mobileHidden: true },
      },
      {
        accessorKey: 'method',
        header: t('Method'),
        size: 76,
        cell: ({ row }) => (
          <span className='text-muted-foreground font-mono'>
            {row.original.method || '—'}
          </span>
        ),
        meta: { label: t('Method') },
      },
      {
        accessorKey: 'route',
        header: t('Route'),
        size: 220,
        cell: ({ row }) => (
          <TruncatedCell className='max-w-60 font-mono'>
            {row.original.route || '—'}
          </TruncatedCell>
        ),
        meta: { label: t('Route') },
      },
      {
        accessorKey: 'status',
        header: 'HTTP',
        size: 60,
        cell: ({ row }) => (
          <span className='font-mono tabular-nums'>
            {row.original.status || '—'}
          </span>
        ),
        meta: { label: 'HTTP' },
      },
      {
        accessorKey: 'success',
        header: t('Result'),
        size: 82,
        cell: ({ row }) => (
          <StatusBadge
            label={row.original.success ? t('Success') : t('Failed')}
            variant={row.original.success ? 'success' : 'danger'}
            copyable={false}
          />
        ),
        meta: { label: t('Result'), mobileBadge: true },
      },
      {
        id: 'details',
        header: t('Details'),
        size: 70,
        enableHiding: false,
        cell: ({ row }) => <AuditLogDetailsDialog entry={row.original} />,
        meta: { label: t('Details') },
      }
    )
    return columns
  }, [accessOnly, t])
}
