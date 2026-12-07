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
import { type ReactNode, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge, type StatusVariant } from '@/components/status-badge'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { CompactDateTimeRangePicker } from '@/features/usage-logs/components/compact-date-time-range-picker'
import { SyncStatusGuidePopover } from '@/features/usage-logs/sync/components/sync-status-guide-popover'
import { toIntlLocale } from '@/i18n/languages'
import dayjs from '@/lib/dayjs'
import { formatNumber } from '@/lib/format'

import {
  DISPATCHER_SYNC_LOGS_QUERY_KEY,
  getDispatcherSyncLogs,
  type DispatcherSyncLog,
} from './dispatcher-api'

const PAGE_SIZE = 10

function getTodayTimeRange(): { startTimestamp: number; endTimestamp: number } {
  const now = dayjs()
  return {
    startTimestamp: now.startOf('day').unix(),
    endTimestamp: now.endOf('day').unix(),
  }
}

function formatUnixTime(ts: number, locale: string | undefined): string {
  if (!ts || ts <= 0) return '-'
  return new Date(ts * 1000).toLocaleString(locale)
}

function formatDuration(ms: number, locale: string | undefined): string {
  if (ms < 1000) return `${formatNumber(ms, locale)} ms`
  return `${formatNumber(Number((ms / 1000).toFixed(2)), locale)} s`
}

function syncStatusVariant(status: string): StatusVariant {
  if (status === 'success') return 'success'
  if (status === 'partial') return 'warning'
  if (status === 'failed') return 'danger'
  return 'neutral'
}

function formatDetailsJSON(raw: string): string {
  if (!raw) return '{}'
  try {
    return JSON.stringify(JSON.parse(raw), null, 2)
  } catch {
    return raw
  }
}

function getSyncTypeLabel(value: string, t: (key: string) => string): string {
  switch (value) {
    case 'usage_sync':
      return t('Usage sync')
    case 'man_usage_sync':
      return t('Batch usage sync')
    case 'dashboard_sync':
      return t('Dashboard sync')
    default:
      return value
  }
}

function getStatusLabel(value: string, t: (key: string) => string): string {
  switch (value) {
    case 'success':
      return t('Success')
    case 'partial':
      return t('Partial')
    case 'failed':
      return t('Failed')
    default:
      return value
  }
}

function getTriggerLabel(value: string, t: (key: string) => string): string {
  switch (value) {
    case 'manual':
      return t('Manual')
    case 'scheduled':
      return t('Scheduled')
    default:
      return value
  }
}

export function DispatcherSyncLogsCard() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)

  const [defaultTimeRange, setDefaultTimeRange] = useState(getTodayTimeRange)
  const [page, setPage] = useState(1)
  const [syncType, setSyncType] = useState('')
  const [status, setStatus] = useState('')
  const [triggerSource, setTriggerSource] = useState('')
  const [startTimestamp, setStartTimestamp] = useState<number | undefined>(
    () => defaultTimeRange.startTimestamp
  )
  const [endTimestamp, setEndTimestamp] = useState<number | undefined>(
    () => defaultTimeRange.endTimestamp
  )
  const [selectedLog, setSelectedLog] = useState<DispatcherSyncLog | null>(null)

  const invalidRange =
    startTimestamp !== undefined &&
    endTimestamp !== undefined &&
    startTimestamp > endTimestamp

  const hasActiveFilters =
    Boolean(syncType) ||
    Boolean(status) ||
    Boolean(triggerSource) ||
    startTimestamp !== defaultTimeRange.startTimestamp ||
    endTimestamp !== defaultTimeRange.endTimestamp

  const resetFilters = () => {
    const nextDefaultTimeRange = getTodayTimeRange()
    setDefaultTimeRange(nextDefaultTimeRange)
    setSyncType('')
    setStatus('')
    setTriggerSource('')
    setStartTimestamp(nextDefaultTimeRange.startTimestamp)
    setEndTimestamp(nextDefaultTimeRange.endTimestamp)
    setPage(1)
  }

  const query = useQuery({
    queryKey: [
      ...DISPATCHER_SYNC_LOGS_QUERY_KEY,
      { page, syncType, status, triggerSource, startTimestamp, endTimestamp },
    ],
    queryFn: () =>
      getDispatcherSyncLogs({
        page,
        pageSize: PAGE_SIZE,
        syncType: syncType || undefined,
        status: status || undefined,
        triggerSource: triggerSource || undefined,
        startTimestamp,
        endTimestamp,
      }),
    enabled: !invalidRange,
    refetchOnWindowFocus: false,
    retry: false,
  })

  const total = query.data?.total ?? 0
  const items = query.data?.items ?? []
  const totalPages = Math.max(1, Math.ceil(total / PAGE_SIZE))

  const columns = useMemo<StaticDataTableColumn<DispatcherSyncLog>[]>(
    () => [
      {
        id: 'started_at',
        header: t('Time'),
        cell: (row) => (
          <span className='font-mono text-xs whitespace-nowrap'>
            {formatUnixTime(row.started_at, locale)}
          </span>
        ),
      },
      {
        id: 'sync_type',
        header: t('Sync type'),
        cell: (row) => (
          <Badge variant='outline'>{getSyncTypeLabel(row.sync_type, t)}</Badge>
        ),
      },
      {
        id: 'trigger_source',
        header: t('Trigger'),
        cell: (row) => (
          <Badge variant='secondary'>
            {getTriggerLabel(row.trigger_source, t)}
          </Badge>
        ),
      },
      {
        id: 'status',
        header: t('Status'),
        cell: (row) => (
          <StatusBadge
            variant={syncStatusVariant(row.status)}
            label={getStatusLabel(row.status, t)}
            copyable={false}
          />
        ),
      },
      {
        id: 'counts',
        header: t('Targets / OK / Failed / Updated'),
        cell: (row) => (
          <span className='font-mono text-xs whitespace-nowrap'>
            {formatNumber(row.target_count, locale)} /{' '}
            {formatNumber(row.success_count, locale)} /{' '}
            <span className={row.failed_count > 0 ? 'text-destructive' : ''}>
              {formatNumber(row.failed_count, locale)}
            </span>{' '}
            / {formatNumber(row.updated_count, locale)}
          </span>
        ),
      },
      {
        id: 'duration',
        header: t('Duration'),
        cell: (row) => (
          <span className='text-muted-foreground font-mono text-xs whitespace-nowrap'>
            {formatDuration(row.duration_ms, locale)}
          </span>
        ),
      },
      {
        id: 'message',
        header: t('Summary'),
        cell: (row) => (
          <div className='max-w-[320px] space-y-0.5 text-xs'>
            {row.error_message && (
              <p
                className='text-destructive truncate'
                title={row.error_message}
              >
                {row.error_message}
              </p>
            )}
            {row.summary && (
              <p
                className='text-muted-foreground truncate font-mono'
                title={row.summary}
              >
                {row.summary}
              </p>
            )}
          </div>
        ),
      },
      {
        id: 'actions',
        header: t('Details'),
        cell: (row) => (
          <Button
            type='button'
            size='sm'
            variant='ghost'
            onClick={() => setSelectedLog(row)}
          >
            {t('View')}
          </Button>
        ),
      },
    ],
    [locale, t]
  )

  const formattedDetails = selectedLog
    ? formatDetailsJSON(selectedLog.details)
    : ''

  let bodyContent: ReactNode
  if (invalidRange) {
    bodyContent = (
      <Alert variant='destructive'>
        <AlertDescription>
          {t('End time must be after start time')}
        </AlertDescription>
      </Alert>
    )
  } else if (query.isPending) {
    bodyContent = <LoadingState />
  } else if (query.isError) {
    bodyContent = (
      <ErrorState
        title={t('Failed to load sync logs')}
        onRetry={() => void query.refetch()}
      />
    )
  } else if (items.length === 0) {
    bodyContent = (
      <EmptyState
        className='min-h-[160px]'
        title={t('No sync logs yet')}
        description={t(
          'Usage and dashboard sync runs will be recorded here once executed.'
        )}
      />
    )
  } else {
    bodyContent = (
      <>
        <StaticDataTable
          columns={columns}
          data={items}
          getRowKey={(row) => row.id}
        />
        <div className='flex flex-wrap items-center justify-between gap-2 text-xs'>
          <span className='text-muted-foreground'>
            {t('Total {{count}} records', {
              count: formatNumber(total, locale),
            })}
          </span>
          <div className='flex items-center gap-2'>
            <Button
              type='button'
              size='sm'
              variant='outline'
              disabled={page <= 1 || query.isFetching}
              onClick={() => setPage((p) => Math.max(1, p - 1))}
            >
              {t('Previous')}
            </Button>
            <span className='text-muted-foreground font-mono'>
              {formatNumber(page, locale)} / {formatNumber(totalPages, locale)}
            </span>
            <Button
              type='button'
              size='sm'
              variant='outline'
              disabled={page >= totalPages || query.isFetching}
              onClick={() => setPage((p) => Math.min(totalPages, p + 1))}
            >
              {t('Next')}
            </Button>
          </div>
        </div>
      </>
    )
  }

  return (
    <div className='space-y-3 rounded-lg border p-4'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div>
          <h3 className='text-sm font-medium'>{t('Usage sync logs')}</h3>
          <p className='text-muted-foreground text-xs'>
            {t(
              'Persisted usage and dashboard synchronization records (Root only).'
            )}
          </p>
        </div>
        <div className='flex flex-wrap items-center gap-2'>
          <div className='w-full sm:w-auto sm:min-w-64'>
            <CompactDateTimeRangePicker
              allowClear
              start={
                startTimestamp !== undefined
                  ? new Date(startTimestamp * 1000)
                  : undefined
              }
              end={
                endTimestamp !== undefined
                  ? new Date(endTimestamp * 1000)
                  : undefined
              }
              onChange={({ start, end }) => {
                setStartTimestamp(
                  start ? Math.floor(start.getTime() / 1000) : undefined
                )
                setEndTimestamp(
                  end ? Math.floor(end.getTime() / 1000) : undefined
                )
                setPage(1)
              }}
            />
          </div>
          <NativeSelect
            aria-label={t('Sync type')}
            value={syncType}
            onChange={(e) => {
              setSyncType(e.target.value)
              setPage(1)
            }}
          >
            <NativeSelectOption value=''>{t('All types')}</NativeSelectOption>
            <NativeSelectOption value='usage_sync'>
              {t('Usage sync')}
            </NativeSelectOption>
            <NativeSelectOption value='man_usage_sync'>
              {t('Batch usage sync')}
            </NativeSelectOption>
            <NativeSelectOption value='dashboard_sync'>
              {t('Dashboard sync')}
            </NativeSelectOption>
          </NativeSelect>
          <NativeSelect
            aria-label={t('Status')}
            value={status}
            onChange={(e) => {
              setStatus(e.target.value)
              setPage(1)
            }}
          >
            <NativeSelectOption value=''>
              {t('All statuses')}
            </NativeSelectOption>
            <NativeSelectOption value='success'>
              {t('Success')}
            </NativeSelectOption>
            <NativeSelectOption value='partial'>
              {t('Partial')}
            </NativeSelectOption>
            <NativeSelectOption value='failed'>
              {t('Failed')}
            </NativeSelectOption>
          </NativeSelect>
          <NativeSelect
            aria-label={t('Trigger')}
            value={triggerSource}
            onChange={(e) => {
              setTriggerSource(e.target.value)
              setPage(1)
            }}
          >
            <NativeSelectOption value=''>
              {t('All triggers')}
            </NativeSelectOption>
            <NativeSelectOption value='scheduled'>
              {t('Scheduled')}
            </NativeSelectOption>
            <NativeSelectOption value='manual'>
              {t('Manual')}
            </NativeSelectOption>
          </NativeSelect>
          <Button
            type='button'
            variant='outline'
            disabled={!hasActiveFilters || query.isFetching}
            onClick={resetFilters}
          >
            {t('Reset')}
          </Button>
          <SyncStatusGuidePopover mode='runs' />
          <Button
            type='button'
            variant='outline'
            disabled={query.isFetching || invalidRange}
            onClick={() => void query.refetch()}
          >
            {t('Refresh')}
          </Button>
        </div>
      </div>

      {bodyContent}

      <Dialog
        open={selectedLog !== null}
        onOpenChange={(open) => {
          if (!open) setSelectedLog(null)
        }}
        title={t('Sync log details')}
        description={
          selectedLog
            ? `${getSyncTypeLabel(selectedLog.sync_type, t)} · ${formatUnixTime(selectedLog.started_at, locale)}`
            : undefined
        }
        footer={
          <div className='flex justify-end gap-2'>
            {selectedLog && (
              <CopyButton value={formattedDetails} variant='outline' size='sm'>
                {t('Copy JSON')}
              </CopyButton>
            )}
            <Button
              type='button'
              variant='outline'
              onClick={() => setSelectedLog(null)}
            >
              {t('Close')}
            </Button>
          </div>
        }
      >
        {selectedLog && (
          <div className='space-y-3 text-xs'>
            <div className='grid gap-2 sm:grid-cols-2'>
              <div>
                <span className='text-muted-foreground'>
                  {t('Sync batch ID')}:{' '}
                </span>
                <span className='font-mono'>
                  #{formatNumber(selectedLog.id, locale)}
                </span>
              </div>
              <div>
                <span className='text-muted-foreground'>{t('Status')}: </span>
                <StatusBadge
                  variant={syncStatusVariant(selectedLog.status)}
                  label={getStatusLabel(selectedLog.status, t)}
                  copyable={false}
                />
              </div>
              <div>
                <span className='text-muted-foreground'>{t('Trigger')}: </span>
                <span>{getTriggerLabel(selectedLog.trigger_source, t)}</span>
              </div>
              <div>
                <span className='text-muted-foreground'>{t('Duration')}: </span>
                <span className='font-mono'>
                  {formatDuration(selectedLog.duration_ms, locale)}
                </span>
              </div>
              {selectedLog.node_name && (
                <div>
                  <span className='text-muted-foreground'>{t('Node')}: </span>
                  <span className='font-mono'>{selectedLog.node_name}</span>
                </div>
              )}
            </div>
            {selectedLog.error_message && (
              <div className='bg-destructive/10 text-destructive rounded-md p-2.5'>
                {selectedLog.error_message}
              </div>
            )}
            {selectedLog.summary && (
              <div className='bg-muted rounded-md p-2.5 font-mono'>
                {selectedLog.summary}
              </div>
            )}
            <pre className='bg-muted max-h-80 overflow-auto rounded-md p-3 font-mono text-xs'>
              {formattedDetails}
            </pre>
          </div>
        )}
      </Dialog>
    </div>
  )
}
