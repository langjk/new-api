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
import type { ColumnDef } from '@tanstack/react-table'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { DataTablePage, useDataTable } from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { StatusBadge, type StatusVariant } from '@/components/status-badge'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import {
  DISPATCHER_PUSH_LOGS_QUERY_KEY,
  getDispatcherPushLogs,
  type DispatcherPushLog,
} from '@/features/system-settings/operations/dispatcher-api'
import { toIntlLocale } from '@/i18n/languages'
import dayjs from '@/lib/dayjs'
import { formatNumber } from '@/lib/format'

import { CompactDateTimeRangePicker } from '../../components/compact-date-time-range-picker'
import {
  LogsFilterField,
  LogsFilterInput,
  LogsFilterToolbar,
} from '../../components/logs-filter-toolbar'
import {
  buildVendorFilterOptions,
  shouldClearSecondaryVendor,
} from '../../lib/vendor-options'

const EMPTY_ITEMS: DispatcherPushLog[] = []

type FilterDraft = {
  downstream: string
  downstreamGroup: string
  action: string
  event: string
  status: string
  triggerSource: string
  primaryVendor: string
  secondaryVendor: string
  channelId: string
  remoteChannelId: string
  keyword: string
  startTimestamp?: number
  endTimestamp?: number
}

const INITIAL_DRAFT: FilterDraft = {
  downstream: '',
  downstreamGroup: '',
  action: '',
  event: '',
  status: '',
  triggerSource: '',
  primaryVendor: '',
  secondaryVendor: '',
  channelId: '',
  remoteChannelId: '',
  keyword: '',
}

function getTodayTimeRange(): Pick<
  FilterDraft,
  'startTimestamp' | 'endTimestamp'
> {
  const now = dayjs()
  return {
    startTimestamp: now.startOf('day').unix(),
    endTimestamp: now.endOf('day').unix(),
  }
}

function formatUnixTime(ts: number | null, locale: string | undefined): string {
  if (!ts || ts <= 0) return '-'
  return new Date(ts * 1000).toLocaleString(locale)
}

function parsePositiveInt(raw: string): number | undefined {
  const trimmed = raw.trim()
  if (!trimmed) return undefined
  const num = Number(trimmed)
  if (!Number.isInteger(num) || num <= 0) return undefined
  return num
}

function getActionLabel(action: string, t: (key: string) => string): string {
  switch (action) {
    case 'create':
      return t('Create channel')
    case 'update_group':
      return t('Update group')
    case 'repush':
      return t('Repush')
    case 'bind':
      return t('Bind channel')
    default:
      return action || '-'
  }
}

function getEventBadge(
  event: string,
  t: (key: string) => string
): { label: string; variant: StatusVariant } {
  switch (event) {
    case 'created':
      return { label: t('Channel created'), variant: 'success' }
    case 'deduplicated':
      return { label: t('Matched existing'), variant: 'info' }
    case 'recovered':
      return { label: t('Recovered ID'), variant: 'cyan' }
    case 'group_updated':
      return { label: t('Group updated'), variant: 'success' }
    case 'repush_reset':
      return { label: t('Repush queued'), variant: 'purple' }
    case 'bound':
      return { label: t('Bound'), variant: 'success' }
    case 'retry':
      return { label: t('Retry scheduled'), variant: 'warning' }
    case 'exhausted':
      return { label: t('Retry exhausted'), variant: 'danger' }
    case 'archived':
      return { label: t('Archived'), variant: 'neutral' }
    case 'blocked':
      return { label: t('Blocked by whitelist'), variant: 'warning' }
    case 'bind_failed':
      return { label: t('Bind failed'), variant: 'danger' }
    default:
      return { label: event || '-', variant: 'neutral' }
  }
}

function getStatusBadge(
  status: string,
  t: (key: string) => string
): { label: string; variant: StatusVariant } {
  switch (status) {
    case 'success':
      return { label: t('Success'), variant: 'success' }
    case 'retry':
      return { label: t('Retrying'), variant: 'warning' }
    case 'failed':
      return { label: t('Failed'), variant: 'danger' }
    case 'skipped':
      return { label: t('Skipped'), variant: 'neutral' }
    default:
      return { label: status || '-', variant: 'neutral' }
  }
}

export function PushLogsViewer() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)

  const [defaultTimeRange, setDefaultTimeRange] = useState(getTodayTimeRange)
  const [draft, setDraft] = useState<FilterDraft>(() => ({
    ...INITIAL_DRAFT,
    ...defaultTimeRange,
  }))
  const [applied, setApplied] = useState<FilterDraft>(() => ({
    ...INITIAL_DRAFT,
    ...defaultTimeRange,
  }))
  const [pagination, setPagination] = useState({ pageIndex: 0, pageSize: 20 })
  const [selected, setSelected] = useState<DispatcherPushLog | null>(null)

  const invalidRange =
    applied.startTimestamp !== undefined &&
    applied.endTimestamp !== undefined &&
    applied.startTimestamp > applied.endTimestamp

  const queryParams = useMemo(
    () => ({
      page: pagination.pageIndex + 1,
      pageSize: pagination.pageSize,
      downstream: applied.downstream || undefined,
      downstreamGroup: applied.downstreamGroup.trim() || undefined,
      action: applied.action || undefined,
      event: applied.event || undefined,
      status: applied.status || undefined,
      triggerSource: applied.triggerSource || undefined,
      creatorParentUsername: applied.primaryVendor || undefined,
      creatorUsername: applied.secondaryVendor || undefined,
      channelId: parsePositiveInt(applied.channelId),
      remoteChannelId: parsePositiveInt(applied.remoteChannelId),
      keyword: applied.keyword.trim() || undefined,
      startTimestamp: applied.startTimestamp,
      endTimestamp: applied.endTimestamp,
    }),
    [applied, pagination]
  )

  const query = useQuery({
    queryKey: [...DISPATCHER_PUSH_LOGS_QUERY_KEY, queryParams],
    queryFn: () => getDispatcherPushLogs(queryParams),
    enabled: !invalidRange,
    refetchOnWindowFocus: false,
    retry: false,
  })

  const downstreams = query.data?.downstreams ?? []
  const creatorParents = query.data?.creator_parents
  const {
    primaryOptions: primaryVendorOptions,
    secondaryOptions: secondaryVendorOptions,
  } = useMemo(
    () =>
      buildVendorFilterOptions({
        creatorUsernames: query.data?.creator_usernames,
        creatorParents: query.data?.creator_parents,
        selectedPrimary: draft.primaryVendor,
        selectedSecondary: draft.secondaryVendor,
      }),
    [
      draft.primaryVendor,
      draft.secondaryVendor,
      query.data?.creator_parents,
      query.data?.creator_usernames,
    ]
  )
  const summary = query.data?.summary ?? {
    success_count: 0,
    retry_count: 0,
    failed_count: 0,
  }

  const columns = useMemo<ColumnDef<DispatcherPushLog>[]>(
    () => [
      {
        id: 'pushed_at',
        header: t('Time'),
        size: 165,
        cell: ({ row }) => {
          const item = row.original
          return (
            <div className='space-y-0.5 whitespace-nowrap'>
              <div className='font-mono text-xs'>
                {formatUnixTime(item.pushed_at, locale)}
              </div>
              <div className='flex items-center gap-1'>
                <Badge variant='secondary' className='h-4 px-1 text-[10px]'>
                  {item.trigger_source === 'manual'
                    ? t('Manual')
                    : t('Scheduled')}
                </Badge>
                {item.attempt > 1 && (
                  <Badge variant='outline' className='h-4 px-1 text-[10px]'>
                    #{formatNumber(item.attempt, locale)}
                  </Badge>
                )}
              </div>
            </div>
          )
        },
      },
      {
        id: 'downstream',
        header: t('Downstream site & group'),
        size: 180,
        cell: ({ row }) => {
          const item = row.original
          return (
            <div className='space-y-0.5'>
              <div>
                <Badge variant='outline' className='font-mono text-xs'>
                  {item.downstream || '-'}
                </Badge>
              </div>
              <div
                className='text-muted-foreground max-w-[170px] truncate text-xs'
                title={item.downstream_group}
              >
                {item.downstream_group || '-'}
              </div>
            </div>
          )
        },
      },
      {
        id: 'master_channel',
        header: t('Master channel'),
        size: 190,
        cell: ({ row }) => {
          const item = row.original
          const ownerLabel = item.creator_parent_username
            ? `${item.creator_parent_username} / ${item.creator_username || t('Unknown')}`
            : item.creator_username
          return (
            <div className='space-y-0.5'>
              <div className='font-mono text-xs font-medium'>
                #{formatNumber(item.channel_id, locale)}
              </div>
              <div
                className='text-muted-foreground max-w-[180px] truncate text-xs'
                title={item.channel_name}
              >
                {item.channel_name || '-'}
              </div>
              {ownerLabel && (
                <div
                  className='text-muted-foreground max-w-[180px] truncate text-[11px]'
                  title={ownerLabel}
                >
                  {ownerLabel}
                </div>
              )}
            </div>
          )
        },
      },
      {
        id: 'remote_channel',
        header: t('Downstream channel'),
        size: 200,
        cell: ({ row }) => {
          const item = row.original
          return (
            <div className='space-y-0.5'>
              <div className='font-mono text-xs font-medium'>
                {item.remote_channel_id > 0
                  ? `#${formatNumber(item.remote_channel_id, locale)}`
                  : '-'}
              </div>
              <div
                className='text-muted-foreground max-w-[190px] truncate text-xs'
                title={item.remote_channel_name}
              >
                {item.remote_channel_name || '-'}
              </div>
            </div>
          )
        },
      },
      {
        id: 'action_event',
        header: t('Action & event'),
        size: 205,
        cell: ({ row }) => {
          const item = row.original
          const ev = getEventBadge(item.event, t)
          return (
            <div className='flex flex-col items-start gap-1'>
              <div className='flex flex-wrap items-center gap-1'>
                <Badge variant='outline' className='h-5 px-1.5 text-[11px]'>
                  {getActionLabel(item.action, t)}
                </Badge>
                <StatusBadge
                  variant={ev.variant}
                  label={ev.label}
                  copyable={false}
                />
              </div>
              {item.stage && (
                <div
                  className='text-muted-foreground max-w-[195px] truncate text-[11px]'
                  title={item.stage}
                >
                  {item.stage}
                </div>
              )}
            </div>
          )
        },
      },
      {
        id: 'result',
        header: t('Result'),
        size: 135,
        cell: ({ row }) => {
          const item = row.original
          const st = getStatusBadge(item.status, t)
          return (
            <div className='flex flex-col items-start gap-0.5 whitespace-nowrap'>
              <StatusBadge
                variant={st.variant}
                label={st.label}
                type='text'
                copyable={false}
                className='text-xs'
              />
              <div className='text-muted-foreground font-mono text-[11px]'>
                {item.http_status > 0 ? `HTTP ${item.http_status} · ` : ''}
                {formatNumber(item.duration_ms, locale)} ms
              </div>
            </div>
          )
        },
      },
      {
        id: 'reason',
        header: t('Reason / Error'),
        size: 240,
        cell: ({ row }) => {
          const item = row.original
          if (!item.error_message) {
            return <span className='text-muted-foreground text-xs'>-</span>
          }
          const colorClass =
            item.status === 'failed'
              ? 'text-destructive'
              : 'text-muted-foreground'
          return (
            <p
              className={`${colorClass} max-w-[230px] truncate text-xs`}
              title={item.error_message}
            >
              {item.error_message}
            </p>
          )
        },
      },
      {
        id: 'actions',
        header: t('Details'),
        size: 72,
        cell: ({ row }) => (
          <Button
            type='button'
            size='sm'
            variant='ghost'
            onClick={() => setSelected(row.original)}
          >
            {t('View')}
          </Button>
        ),
      },
    ],
    [locale, t]
  )

  const { table } = useDataTable({
    columns,
    data: query.isError ? EMPTY_ITEMS : (query.data?.items ?? EMPTY_ITEMS),
    getRowId: (entry) => String(entry.id),
    totalCount: query.isError ? 0 : (query.data?.total ?? 0),
    pagination,
    onPaginationChange: (updater) => {
      if (query.isFetching || query.isError) return
      setPagination((prev) =>
        typeof updater === 'function' ? updater(prev) : updater
      )
    },
    enableRowSelection: false,
    enableSorting: false,
    manualFiltering: true,
    manualPagination: true,
  })

  const applyImmediate = (patch: Partial<FilterDraft>) => {
    const next = { ...draft, ...patch }
    setDraft(next)
    setApplied(next)
    setPagination((prev) => ({ ...prev, pageIndex: 0 }))
  }

  const applySearch = () => {
    const nextInvalid =
      draft.startTimestamp !== undefined &&
      draft.endTimestamp !== undefined &&
      draft.startTimestamp > draft.endTimestamp
    const unchanged =
      pagination.pageIndex === 0 &&
      draft.downstream === applied.downstream &&
      draft.downstreamGroup === applied.downstreamGroup &&
      draft.action === applied.action &&
      draft.event === applied.event &&
      draft.status === applied.status &&
      draft.triggerSource === applied.triggerSource &&
      draft.primaryVendor === applied.primaryVendor &&
      draft.secondaryVendor === applied.secondaryVendor &&
      draft.channelId === applied.channelId &&
      draft.remoteChannelId === applied.remoteChannelId &&
      draft.keyword === applied.keyword &&
      draft.startTimestamp === applied.startTimestamp &&
      draft.endTimestamp === applied.endTimestamp
    setApplied(draft)
    setPagination((prev) => ({ ...prev, pageIndex: 0 }))
    if (unchanged && !nextInvalid) {
      void query.refetch()
    }
  }

  const resetFilters = () => {
    const nextDefaultTimeRange = getTodayTimeRange()
    const nextDraft: FilterDraft = {
      ...INITIAL_DRAFT,
      ...nextDefaultTimeRange,
    }
    setDefaultTimeRange(nextDefaultTimeRange)
    setDraft(nextDraft)
    setApplied(nextDraft)
    setPagination((prev) => ({ ...prev, pageIndex: 0 }))
  }

  const advancedFilterCount = [
    draft.triggerSource,
    draft.downstreamGroup.trim(),
    draft.channelId.trim(),
    draft.remoteChannelId.trim(),
    draft.keyword.trim(),
  ].filter(Boolean).length
  const primaryFilterCount = [
    draft.downstream,
    draft.action,
    draft.event,
    draft.status,
    draft.primaryVendor,
    draft.secondaryVendor,
  ].filter(Boolean).length
  const hasCustomTimeRange =
    draft.startTimestamp !== defaultTimeRange.startTimestamp ||
    draft.endTimestamp !== defaultTimeRange.endTimestamp
  const hasActiveFilters =
    hasCustomTimeRange || primaryFilterCount > 0 || advancedFilterCount > 0

  const dateRangeFilter = (
    <LogsFilterField wide>
      <CompactDateTimeRangePicker
        allowClear
        start={
          draft.startTimestamp !== undefined
            ? new Date(draft.startTimestamp * 1000)
            : undefined
        }
        end={
          draft.endTimestamp !== undefined
            ? new Date(draft.endTimestamp * 1000)
            : undefined
        }
        onChange={({ start, end }) =>
          applyImmediate({
            startTimestamp: start
              ? Math.floor(start.getTime() / 1000)
              : undefined,
            endTimestamp: end ? Math.floor(end.getTime() / 1000) : undefined,
          })
        }
      />
    </LogsFilterField>
  )

  const primarySelectFilters = (
    <>
      <LogsFilterField>
        <NativeSelect
          aria-label={t('Downstream site')}
          className='w-full'
          value={draft.downstream}
          onChange={(e) => applyImmediate({ downstream: e.target.value })}
        >
          <NativeSelectOption value=''>
            {t('All downstreams')}
          </NativeSelectOption>
          {downstreams.map((name) => (
            <NativeSelectOption key={name} value={name}>
              {name}
            </NativeSelectOption>
          ))}
        </NativeSelect>
      </LogsFilterField>

      <LogsFilterField>
        <NativeSelect
          aria-label={t('Push action')}
          className='w-full'
          value={draft.action}
          onChange={(e) => applyImmediate({ action: e.target.value })}
        >
          <NativeSelectOption value=''>{t('All actions')}</NativeSelectOption>
          <NativeSelectOption value='create'>
            {t('Create channel')}
          </NativeSelectOption>
          <NativeSelectOption value='update_group'>
            {t('Update group')}
          </NativeSelectOption>
          <NativeSelectOption value='repush'>{t('Repush')}</NativeSelectOption>
          <NativeSelectOption value='bind'>
            {t('Bind channel')}
          </NativeSelectOption>
        </NativeSelect>
      </LogsFilterField>

      <LogsFilterField>
        <NativeSelect
          aria-label={t('Event')}
          className='w-full'
          value={draft.event}
          onChange={(e) => applyImmediate({ event: e.target.value })}
        >
          <NativeSelectOption value=''>{t('All events')}</NativeSelectOption>
          <NativeSelectOption value='created'>
            {t('Channel created')}
          </NativeSelectOption>
          <NativeSelectOption value='deduplicated'>
            {t('Matched existing')}
          </NativeSelectOption>
          <NativeSelectOption value='recovered'>
            {t('Recovered ID')}
          </NativeSelectOption>
          <NativeSelectOption value='group_updated'>
            {t('Group updated')}
          </NativeSelectOption>
          <NativeSelectOption value='repush_reset'>
            {t('Repush queued')}
          </NativeSelectOption>
          <NativeSelectOption value='bound'>{t('Bound')}</NativeSelectOption>
          <NativeSelectOption value='retry'>
            {t('Retry scheduled')}
          </NativeSelectOption>
          <NativeSelectOption value='exhausted'>
            {t('Retry exhausted')}
          </NativeSelectOption>
          <NativeSelectOption value='archived'>
            {t('Archived')}
          </NativeSelectOption>
          <NativeSelectOption value='blocked'>
            {t('Blocked by whitelist')}
          </NativeSelectOption>
          <NativeSelectOption value='bind_failed'>
            {t('Bind failed')}
          </NativeSelectOption>
        </NativeSelect>
      </LogsFilterField>

      <LogsFilterField>
        <NativeSelect
          aria-label={t('Status')}
          className='w-full'
          value={draft.status}
          onChange={(e) => applyImmediate({ status: e.target.value })}
        >
          <NativeSelectOption value=''>{t('All statuses')}</NativeSelectOption>
          <NativeSelectOption value='success'>
            {t('Success')}
          </NativeSelectOption>
          <NativeSelectOption value='retry'>{t('Retrying')}</NativeSelectOption>
          <NativeSelectOption value='failed'>{t('Failed')}</NativeSelectOption>
          <NativeSelectOption value='skipped'>
            {t('Skipped')}
          </NativeSelectOption>
        </NativeSelect>
      </LogsFilterField>

      <LogsFilterField>
        <NativeSelect
          aria-label={t('Primary vendor')}
          className='w-full'
          value={draft.primaryVendor}
          onChange={(e) => {
            const nextPrimary = e.target.value
            const nextSecondary = shouldClearSecondaryVendor(
              nextPrimary,
              draft.secondaryVendor,
              creatorParents
            )
              ? ''
              : draft.secondaryVendor
            applyImmediate({
              primaryVendor: nextPrimary,
              secondaryVendor: nextSecondary,
            })
          }}
        >
          <NativeSelectOption value=''>
            {t('All primary vendors')}
          </NativeSelectOption>
          {primaryVendorOptions.map((option) => (
            <NativeSelectOption key={option.value} value={option.value}>
              {option.label}
            </NativeSelectOption>
          ))}
        </NativeSelect>
      </LogsFilterField>

      <LogsFilterField>
        <NativeSelect
          aria-label={t('Secondary vendor')}
          className='w-full'
          value={draft.secondaryVendor}
          onChange={(e) => applyImmediate({ secondaryVendor: e.target.value })}
        >
          <NativeSelectOption value=''>
            {t('All secondary vendors')}
          </NativeSelectOption>
          {secondaryVendorOptions.map((option) => (
            <NativeSelectOption key={option.value} value={option.value}>
              {option.label}
            </NativeSelectOption>
          ))}
        </NativeSelect>
      </LogsFilterField>
    </>
  )

  const advancedFilters = (
    <>
      <LogsFilterField>
        <NativeSelect
          aria-label={t('Trigger')}
          className='w-full'
          value={draft.triggerSource}
          onChange={(e) => applyImmediate({ triggerSource: e.target.value })}
        >
          <NativeSelectOption value=''>{t('All triggers')}</NativeSelectOption>
          <NativeSelectOption value='scheduled'>
            {t('Scheduled')}
          </NativeSelectOption>
          <NativeSelectOption value='manual'>{t('Manual')}</NativeSelectOption>
        </NativeSelect>
      </LogsFilterField>

      <LogsFilterField>
        <LogsFilterInput
          aria-label={t('Downstream group')}
          placeholder={t('Downstream group')}
          value={draft.downstreamGroup}
          onChange={(e) =>
            setDraft((prev) => ({
              ...prev,
              downstreamGroup: e.target.value,
            }))
          }
          onKeyDown={(e) => {
            if (e.key === 'Enter') applySearch()
          }}
        />
      </LogsFilterField>

      <LogsFilterField>
        <LogsFilterInput
          aria-label={t('Master channel ID')}
          placeholder={t('Master channel ID')}
          value={draft.channelId}
          onChange={(e) =>
            setDraft((prev) => ({ ...prev, channelId: e.target.value }))
          }
          onKeyDown={(e) => {
            if (e.key === 'Enter') applySearch()
          }}
        />
      </LogsFilterField>

      <LogsFilterField>
        <LogsFilterInput
          aria-label={t('Remote channel ID')}
          placeholder={t('Remote channel ID')}
          value={draft.remoteChannelId}
          onChange={(e) =>
            setDraft((prev) => ({
              ...prev,
              remoteChannelId: e.target.value,
            }))
          }
          onKeyDown={(e) => {
            if (e.key === 'Enter') applySearch()
          }}
        />
      </LogsFilterField>

      <LogsFilterField wide>
        <LogsFilterInput
          aria-label={t('Search channel, group, stage, or error')}
          placeholder={t('Search channel, group, stage, or error')}
          value={draft.keyword}
          onChange={(e) =>
            setDraft((prev) => ({ ...prev, keyword: e.target.value }))
          }
          onKeyDown={(e) => {
            if (e.key === 'Enter') applySearch()
          }}
        />
      </LogsFilterField>
    </>
  )

  const statsBar = (
    <div className='flex flex-wrap items-center gap-x-3 gap-y-1 text-xs'>
      <div className='flex items-center gap-1.5'>
        <span className='text-muted-foreground'>{t('Records')}:</span>
        <span className='font-mono font-medium'>
          {formatNumber(query.data?.total ?? 0, locale)}
        </span>
      </div>
      <div className='flex items-center gap-1.5'>
        <span className='text-muted-foreground'>{t('Success')}:</span>
        <span className='text-primary font-mono font-medium'>
          {formatNumber(summary.success_count, locale)}
        </span>
      </div>
      <div className='flex items-center gap-1.5'>
        <span className='text-muted-foreground'>{t('Retrying')}:</span>
        <span className='font-mono font-medium'>
          {formatNumber(summary.retry_count, locale)}
        </span>
      </div>
      <div className='flex items-center gap-1.5'>
        <span className='text-muted-foreground'>{t('Failed')}:</span>
        <span
          className={
            summary.failed_count > 0
              ? 'text-destructive font-mono font-medium'
              : 'font-mono font-medium'
          }
        >
          {formatNumber(summary.failed_count, locale)}
        </span>
      </div>
    </div>
  )

  const selectedJSON = useMemo(() => {
    if (!selected) return ''
    if (!selected.details) return JSON.stringify(selected, null, 2)
    try {
      const parsedDetails: unknown = JSON.parse(selected.details)
      return JSON.stringify({ ...selected, details: parsedDetails }, null, 2)
    } catch {
      return JSON.stringify(selected, null, 2)
    }
  }, [selected])

  let selectedDescription: string | undefined
  if (selected) {
    const channelLabel =
      selected.remote_channel_id > 0
        ? `#${formatNumber(selected.remote_channel_id, locale)}`
        : `#${formatNumber(selected.channel_id, locale)}`
    selectedDescription = `${selected.downstream || '-'} · ${channelLabel} · ${formatUnixTime(selected.pushed_at, locale)}`
  }

  return (
    <div className='flex h-full min-h-0 flex-col'>
      <DataTablePage
        table={table}
        columns={columns}
        isLoading={query.isPending && !invalidRange}
        isFetching={query.isFetching}
        emptyTitle={
          query.isError ? t('Failed to load push logs') : t('No push logs yet')
        }
        paginationInFooter
        className='h-auto min-h-0 flex-1'
        applyHeaderSize
        getColumnClassName={() => 'py-2'}
        tableClassName='[&_[data-slot=table]]:text-[13px] [&_[data-slot=table]_td]:text-[13px] [&_[data-slot=table]_th]:text-[13px]'
        toolbar={
          <div className='shrink-0 space-y-2'>
            <LogsFilterToolbar
              table={table}
              stats={statsBar}
              primaryFilters={
                <>
                  {dateRangeFilter}
                  {primarySelectFilters}
                </>
              }
              advancedFilters={advancedFilters}
              mobilePinnedFilters={dateRangeFilter}
              mobileFilters={
                <>
                  {primarySelectFilters}
                  {advancedFilters}
                </>
              }
              mobileFilterCount={primaryFilterCount + advancedFilterCount}
              advancedFilterCount={advancedFilterCount}
              hasAdvancedActiveFilters={advancedFilterCount > 0}
              hasActiveFilters={hasActiveFilters}
              searchLoading={query.isFetching}
              onSearch={applySearch}
              onReset={resetFilters}
              actionEnd={
                <Button
                  type='button'
                  variant='outline'
                  disabled={query.isFetching || invalidRange}
                  onClick={() => void query.refetch()}
                >
                  {t('Refresh')}
                </Button>
              }
            />

            {invalidRange && (
              <Alert variant='destructive'>
                <AlertDescription>
                  {t('End time must be after start time')}
                </AlertDescription>
              </Alert>
            )}

            {query.isError && (
              <Alert variant='destructive'>
                <AlertDescription className='flex items-center justify-between gap-2'>
                  <span>{t('Failed to load push logs')}</span>
                  <Button
                    type='button'
                    size='sm'
                    variant='outline'
                    onClick={() => void query.refetch()}
                  >
                    {t('Retry')}
                  </Button>
                </AlertDescription>
              </Alert>
            )}
          </div>
        }
      />

      <Dialog
        open={selected !== null}
        onOpenChange={(open) => {
          if (!open) setSelected(null)
        }}
        title={t('Push log details')}
        description={selectedDescription}
        footer={
          <div className='flex justify-end gap-2'>
            {selected && (
              <CopyButton value={selectedJSON} variant='outline' size='sm'>
                {t('Copy JSON')}
              </CopyButton>
            )}
            <Button
              type='button'
              variant='outline'
              onClick={() => setSelected(null)}
            >
              {t('Close')}
            </Button>
          </div>
        }
      >
        {selected && (
          <div className='space-y-3 text-xs'>
            <div className='grid gap-2 sm:grid-cols-2'>
              <div>
                <span className='text-muted-foreground'>
                  {t('Master channel')}:{' '}
                </span>
                <span className='font-mono'>
                  #{formatNumber(selected.channel_id, locale)}
                  {selected.channel_name ? ` (${selected.channel_name})` : ''}
                </span>
              </div>
              {selected.creator_username && (
                <div>
                  <span className='text-muted-foreground'>{t('Vendor')}: </span>
                  <span className='font-mono'>
                    {selected.creator_parent_username
                      ? `${selected.creator_parent_username} / ${selected.creator_username}`
                      : selected.creator_username}
                  </span>
                </div>
              )}
              <div>
                <span className='text-muted-foreground'>
                  {t('Downstream channel')}:{' '}
                </span>
                <span className='font-mono'>
                  {selected.remote_channel_id > 0
                    ? `#${formatNumber(selected.remote_channel_id, locale)}`
                    : '-'}
                  {selected.remote_channel_name
                    ? ` (${selected.remote_channel_name})`
                    : ''}
                </span>
              </div>
              <div>
                <span className='text-muted-foreground'>
                  {t('Downstream site & group')}:{' '}
                </span>
                <span className='font-mono'>
                  {selected.downstream || '-'} /{' '}
                  {selected.downstream_group || '-'}
                </span>
              </div>
              <div>
                <span className='text-muted-foreground'>
                  {t('Push action')}:{' '}
                </span>
                <span className='font-mono'>
                  {getActionLabel(selected.action, t)} ·{' '}
                  {getEventBadge(selected.event, t).label}
                </span>
              </div>
              <div>
                <span className='text-muted-foreground'>{t('Stage')}: </span>
                <span>{selected.stage || '-'}</span>
              </div>
              <div>
                <span className='text-muted-foreground'>{t('Result')}: </span>
                <span className='font-mono'>
                  {getStatusBadge(selected.status, t).label}
                  {selected.http_status > 0
                    ? ` · HTTP ${selected.http_status}`
                    : ''}{' '}
                  · {formatNumber(selected.duration_ms, locale)} ms
                </span>
              </div>
            </div>
            {selected.error_message && (
              <div className='bg-destructive/10 text-destructive rounded-md p-2.5 break-all'>
                {selected.error_message}
              </div>
            )}
            <pre className='bg-muted max-h-96 overflow-auto rounded-md p-3 font-mono text-xs'>
              {selectedJSON}
            </pre>
          </div>
        )}
      </Dialog>
    </div>
  )
}
