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
import { useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { DataTablePage, useDataTable } from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { StatusBadge, type StatusVariant } from '@/components/status-badge'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Switch } from '@/components/ui/switch'
import {
  DISPATCHER_CHANNEL_SYNC_LOGS_QUERY_KEY,
  getDispatcherChannelSyncLogs,
  type ChannelSyncLogScope,
  type DispatcherChannelSyncLog,
} from '@/features/system-settings/operations/dispatcher-api'
import { toIntlLocale } from '@/i18n/languages'
import dayjs from '@/lib/dayjs'
import { formatLogQuota, formatNumber } from '@/lib/format'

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
import { SyncStatusGuidePopover } from './sync-status-guide-popover'

const EMPTY_ITEMS: DispatcherChannelSyncLog[] = []

type FilterDraft = {
  downstream: string
  downstreamGroup: string
  syncType: string
  triggerSource: string
  event: string
  status: string
  remoteStatus: string
  sourceTable: string
  primaryVendor: string
  secondaryVendor: string
  channelId: string
  remoteChannelId: string
  syncLogId: string
  keyword: string
  onlyDelta: boolean
  startTimestamp?: number
  endTimestamp?: number
}

const DEFAULT_ONLY_DELTA = true

const INITIAL_DRAFT: FilterDraft = {
  downstream: '',
  downstreamGroup: '',
  syncType: '',
  triggerSource: '',
  event: '',
  status: '',
  remoteStatus: '',
  sourceTable: '',
  primaryVendor: '',
  secondaryVendor: '',
  channelId: '',
  remoteChannelId: '',
  syncLogId: '',
  keyword: '',
  onlyDelta: DEFAULT_ONLY_DELTA,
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

function getEventBadge(
  event: string,
  t: (key: string) => string
): { label: string; variant: StatusVariant } {
  switch (event) {
    case 'quota_changed':
      return { label: t('Usage changed'), variant: 'info' }
    case 'marked_dead':
      return { label: t('Marked disabled'), variant: 'danger' }
    case 'reactivated':
      return { label: t('Reactivated'), variant: 'success' }
    case 'settled':
      return { label: t('Settled'), variant: 'purple' }
    case 'finalized':
      return { label: t('Lifecycle ended'), variant: 'neutral' }
    case 'ban_updated':
      return { label: t('Ban info updated'), variant: 'warning' }
    case 'ban_recheck':
      return { label: t('30m ban readback'), variant: 'cyan' }
    case 'post_ban_monitor':
      return { label: t('Post-30m status monitor'), variant: 'blue' }
    case 'fetch_failed':
      return { label: t('Fetch failed'), variant: 'danger' }
    default:
      return { label: event || '-', variant: 'neutral' }
  }
}

const BAN_READBACK_WINDOW_SECONDS = 1800

function getDeadCheckMarker(
  item: DispatcherChannelSyncLog,
  t: (key: string) => string
): string | null {
  if (
    item.event === 'marked_dead' ||
    item.event === 'reactivated' ||
    item.event === 'finalized' ||
    item.event === 'fetch_failed' ||
    item.event === 'ban_recheck' ||
    item.event === 'post_ban_monitor'
  ) {
    return null
  }
  if (item.event === 'settled') {
    return t('Post-30m status monitor')
  }
  const isDisabledRemote = item.remote_status === 2 || item.remote_status === 3
  if (
    isDisabledRemote &&
    (item.event === 'quota_changed' || item.event === 'ban_updated') &&
    item.ban_time !== null &&
    item.ban_time > 0
  ) {
    if (item.synced_at < item.ban_time + BAN_READBACK_WINDOW_SECONDS) {
      return t('30m ban readback')
    }
    return t('Post-30m status monitor')
  }
  return null
}

function getRemoteStatusBadge(
  status: number | null,
  t: (key: string) => string
): { label: string; variant: StatusVariant } {
  if (status === 1) return { label: t('Enabled'), variant: 'success' }
  if (status === 2) return { label: t('Manually disabled'), variant: 'warning' }
  if (status === 3) return { label: t('Auto disabled'), variant: 'danger' }
  return { label: t('Unknown'), variant: 'neutral' }
}

function formatDeltaQuota(delta: number): string {
  if (delta > 0) return `+${formatLogQuota(delta)}`
  if (delta < 0) return `-${formatLogQuota(Math.abs(delta))}`
  return formatLogQuota(0)
}

function buildInitialDraft(
  defaultTimeRange: Pick<FilterDraft, 'startTimestamp' | 'endTimestamp'>,
  initialChannelId?: string,
  initialOnlyDelta?: boolean
): FilterDraft {
  const normalizedChannelId = initialChannelId?.trim() ?? ''
  if (normalizedChannelId) {
    return {
      ...INITIAL_DRAFT,
      channelId: normalizedChannelId,
      onlyDelta: initialOnlyDelta ?? false,
      startTimestamp: undefined,
      endTimestamp: undefined,
    }
  }
  return {
    ...INITIAL_DRAFT,
    onlyDelta: initialOnlyDelta ?? DEFAULT_ONLY_DELTA,
    ...defaultTimeRange,
  }
}

type ChannelSyncLogsViewerProps = {
  /** Defaults to 'all' (Root). 'own' shows the trimmed view of the caller's channels. */
  scope?: ChannelSyncLogScope
  /** Pre-filter to a master channel ID (e.g. jumped from the Channels table). */
  initialChannelId?: string
  /** Optional override for the initial "Usage changed only" switch. */
  initialOnlyDelta?: boolean
  /** Called when filters are reset so route search params stay in sync. */
  onResetSearch?: () => void
}

export function ChannelSyncLogsViewer(props: ChannelSyncLogsViewerProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const scope = props.scope ?? 'all'
  const ownScope = scope === 'own'
  const normalizedInitialChannelId = props.initialChannelId?.trim() ?? ''
  const initialFilterKey = `${normalizedInitialChannelId}:${String(props.initialOnlyDelta ?? '')}`
  const prevInitialFilterKeyRef = useRef(initialFilterKey)

  const [defaultTimeRange, setDefaultTimeRange] = useState(getTodayTimeRange)
  const [draft, setDraft] = useState<FilterDraft>(() =>
    buildInitialDraft(
      defaultTimeRange,
      normalizedInitialChannelId,
      props.initialOnlyDelta
    )
  )
  const [applied, setApplied] = useState<FilterDraft>(() =>
    buildInitialDraft(
      defaultTimeRange,
      normalizedInitialChannelId,
      props.initialOnlyDelta
    )
  )
  const [pagination, setPagination] = useState({ pageIndex: 0, pageSize: 20 })
  const [selected, setSelected] = useState<DispatcherChannelSyncLog | null>(
    null
  )

  useEffect(() => {
    if (prevInitialFilterKeyRef.current === initialFilterKey) return
    prevInitialFilterKeyRef.current = initialFilterKey
    const nextDraft = buildInitialDraft(
      defaultTimeRange,
      normalizedInitialChannelId,
      props.initialOnlyDelta
    )
    setDraft(nextDraft)
    setApplied(nextDraft)
    setPagination((prev) => ({ ...prev, pageIndex: 0 }))
  }, [
    defaultTimeRange,
    initialFilterKey,
    normalizedInitialChannelId,
    props.initialOnlyDelta,
  ])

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
      syncType: applied.syncType || undefined,
      triggerSource: applied.triggerSource || undefined,
      event: applied.event || undefined,
      status: applied.status || undefined,
      remoteStatus: parsePositiveInt(applied.remoteStatus),
      sourceTable: applied.sourceTable || undefined,
      creatorParentUsername: ownScope
        ? undefined
        : applied.primaryVendor || undefined,
      creatorUsername: applied.secondaryVendor || undefined,
      channelId: parsePositiveInt(applied.channelId),
      remoteChannelId: parsePositiveInt(applied.remoteChannelId),
      syncLogId: ownScope ? undefined : parsePositiveInt(applied.syncLogId),
      keyword: applied.keyword.trim() || undefined,
      onlyDelta: applied.onlyDelta || undefined,
      startTimestamp: applied.startTimestamp,
      endTimestamp: applied.endTimestamp,
    }),
    [applied, ownScope, pagination]
  )

  const query = useQuery({
    queryKey: [...DISPATCHER_CHANNEL_SYNC_LOGS_QUERY_KEY, scope, queryParams],
    queryFn: () => getDispatcherChannelSyncLogs(queryParams, scope),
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
        selectedPrimary: ownScope ? '' : draft.primaryVendor,
        selectedSecondary: draft.secondaryVendor,
      }),
    [
      draft.primaryVendor,
      draft.secondaryVendor,
      ownScope,
      query.data?.creator_parents,
      query.data?.creator_usernames,
    ]
  )
  const summary = query.data?.summary ?? {
    total_delta_quota: 0,
    failed_count: 0,
    dead_count: 0,
  }

  const columns = useMemo<ColumnDef<DispatcherChannelSyncLog>[]>(
    () => [
      {
        id: 'synced_at',
        header: t('Time'),
        size: 165,
        cell: ({ row }) => {
          const item = row.original
          return (
            <div className='space-y-0.5 whitespace-nowrap'>
              <div className='font-mono text-xs'>
                {formatUnixTime(item.synced_at, locale)}
              </div>
              <div className='flex items-center gap-1'>
                <Badge variant='secondary' className='h-4 px-1 text-[10px]'>
                  {item.trigger_source === 'manual'
                    ? t('Manual')
                    : t('Scheduled')}
                </Badge>
                {item.sync_type === 'man_usage_sync' && (
                  <Badge variant='outline' className='h-4 px-1 text-[10px]'>
                    {t('Batch usage sync')}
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
              <div className='flex items-center gap-1.5'>
                <Badge variant='outline' className='font-mono text-xs'>
                  {item.downstream}
                </Badge>
                {item.source_table === 'dispatch_history' && (
                  <Badge variant='secondary' className='h-4 px-1 text-[10px]'>
                    {t('Historical')}
                  </Badge>
                )}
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
        id: 'remote_channel',
        header: t('Downstream channel'),
        size: 200,
        cell: ({ row }) => {
          const item = row.original
          return (
            <div className='space-y-0.5'>
              <div className='font-mono text-xs font-medium'>
                #{formatNumber(item.remote_channel_id, locale)}
              </div>
              {!ownScope && (
                <div
                  className='text-muted-foreground max-w-[190px] truncate text-xs'
                  title={item.remote_channel_name}
                >
                  {item.remote_channel_name || '-'}
                </div>
              )}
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
        id: 'quota',
        header: t('Usage delta'),
        size: 190,
        cell: ({ row }) => {
          const item = row.original
          let deltaClass = 'text-muted-foreground'
          if (item.delta_quota > 0) deltaClass = 'text-primary font-medium'
          else if (item.delta_quota < 0) deltaClass = 'text-warning font-medium'
          return (
            <div className='space-y-0.5 font-mono text-xs whitespace-nowrap'>
              <div className={deltaClass}>
                {formatDeltaQuota(item.delta_quota)}
              </div>
              <div className='text-muted-foreground text-[11px]'>
                {item.prev_used_quota !== null
                  ? formatLogQuota(item.prev_used_quota)
                  : '-'}{' '}
                →{' '}
                {item.used_quota !== null
                  ? formatLogQuota(item.used_quota)
                  : '-'}
              </div>
            </div>
          )
        },
      },
      {
        id: 'status_event',
        header: t('Event & downstream status'),
        size: 195,
        cell: ({ row }) => {
          const item = row.original
          const ev = getEventBadge(item.event, t)
          const rs = getRemoteStatusBadge(item.remote_status, t)
          const deadCheckMarker = getDeadCheckMarker(item, t)
          return (
            <div className='flex flex-col items-start gap-1'>
              <div className='flex flex-wrap items-center gap-1'>
                <StatusBadge
                  variant={ev.variant}
                  label={ev.label}
                  copyable={false}
                />
                {deadCheckMarker && (
                  <Badge
                    variant='outline'
                    className='h-4 px-1 text-[10px] font-normal'
                  >
                    {deadCheckMarker}
                  </Badge>
                )}
              </div>
              {item.remote_status !== null && (
                <StatusBadge
                  variant={rs.variant}
                  label={rs.label}
                  type='text'
                  copyable={false}
                  className='text-xs'
                />
              )}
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
          // An owner's error_message is a fixed English sentence that is an
          // i18n key; ban reasons are downstream text and are shown as is.
          let msg = item.ban_reason
          if (item.error_message) {
            msg = ownScope ? t(item.error_message) : item.error_message
          }
          if (!msg) {
            return <span className='text-muted-foreground text-xs'>-</span>
          }
          return (
            <p
              className={
                item.error_message
                  ? 'text-destructive max-w-[230px] truncate text-xs'
                  : 'text-muted-foreground max-w-[230px] truncate text-xs'
              }
              title={msg}
            >
              {msg}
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
    [locale, ownScope, t]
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
      draft.syncType === applied.syncType &&
      draft.triggerSource === applied.triggerSource &&
      draft.event === applied.event &&
      draft.status === applied.status &&
      draft.remoteStatus === applied.remoteStatus &&
      draft.sourceTable === applied.sourceTable &&
      draft.primaryVendor === applied.primaryVendor &&
      draft.secondaryVendor === applied.secondaryVendor &&
      draft.channelId === applied.channelId &&
      draft.remoteChannelId === applied.remoteChannelId &&
      draft.syncLogId === applied.syncLogId &&
      draft.keyword === applied.keyword &&
      draft.onlyDelta === applied.onlyDelta &&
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
    props.onResetSearch?.()
  }

  const advancedFilterCount = [
    draft.status,
    draft.syncType,
    draft.triggerSource,
    draft.sourceTable,
    draft.downstreamGroup.trim(),
    draft.channelId.trim(),
    draft.remoteChannelId.trim(),
    ownScope ? '' : draft.syncLogId.trim(),
    draft.keyword.trim(),
  ].filter(Boolean).length
  const primaryFilterCount = [
    draft.downstream,
    draft.event,
    draft.remoteStatus,
    ownScope ? '' : draft.primaryVendor,
    draft.secondaryVendor,
    draft.onlyDelta !== DEFAULT_ONLY_DELTA,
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
          aria-label={t('Event')}
          className='w-full'
          value={draft.event}
          onChange={(e) => applyImmediate({ event: e.target.value })}
        >
          <NativeSelectOption value=''>{t('All events')}</NativeSelectOption>
          <NativeSelectOption value='quota_changed'>
            {t('Usage changed')}
          </NativeSelectOption>
          <NativeSelectOption value='marked_dead'>
            {t('Marked disabled')}
          </NativeSelectOption>
          <NativeSelectOption value='reactivated'>
            {t('Reactivated')}
          </NativeSelectOption>
          <NativeSelectOption value='settled'>
            {t('Settled')}
          </NativeSelectOption>
          <NativeSelectOption value='finalized'>
            {t('Lifecycle ended')}
          </NativeSelectOption>
          <NativeSelectOption value='ban_updated'>
            {t('Ban info updated')}
          </NativeSelectOption>
          <NativeSelectOption value='ban_recheck'>
            {t('30m ban readback')}
          </NativeSelectOption>
          <NativeSelectOption value='post_ban_monitor'>
            {t('Post-30m status monitor')}
          </NativeSelectOption>
          <NativeSelectOption value='fetch_failed'>
            {t('Fetch failed')}
          </NativeSelectOption>
        </NativeSelect>
      </LogsFilterField>

      <LogsFilterField>
        <NativeSelect
          aria-label={t('Downstream status')}
          className='w-full'
          value={draft.remoteStatus}
          onChange={(e) => applyImmediate({ remoteStatus: e.target.value })}
        >
          <NativeSelectOption value=''>
            {t('All downstream statuses')}
          </NativeSelectOption>
          <NativeSelectOption value='1'>{t('Enabled')}</NativeSelectOption>
          <NativeSelectOption value='2'>
            {t('Manually disabled')}
          </NativeSelectOption>
          <NativeSelectOption value='3'>
            {t('Auto disabled')}
          </NativeSelectOption>
        </NativeSelect>
      </LogsFilterField>

      {!ownScope && (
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
      )}

      {(!ownScope || secondaryVendorOptions.length > 0) && (
        <LogsFilterField>
          <NativeSelect
            aria-label={t('Secondary vendor')}
            className='w-full'
            value={draft.secondaryVendor}
            onChange={(e) =>
              applyImmediate({ secondaryVendor: e.target.value })
            }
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
      )}

      <LogsFilterField>
        <div className='border-input flex h-8 items-center gap-2 rounded-lg border px-2.5'>
          <Switch
            id='sync-logs-only-delta'
            checked={draft.onlyDelta}
            onCheckedChange={(checked) =>
              applyImmediate({ onlyDelta: checked })
            }
          />
          <Label
            htmlFor='sync-logs-only-delta'
            className='cursor-pointer truncate text-xs'
          >
            {t('Usage changed only')}
          </Label>
        </div>
      </LogsFilterField>
    </>
  )

  const advancedFilters = (
    <>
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
          <NativeSelectOption value='failed'>{t('Failed')}</NativeSelectOption>
        </NativeSelect>
      </LogsFilterField>

      <LogsFilterField>
        <NativeSelect
          aria-label={t('Sync type')}
          className='w-full'
          value={draft.syncType}
          onChange={(e) => applyImmediate({ syncType: e.target.value })}
        >
          <NativeSelectOption value=''>{t('All types')}</NativeSelectOption>
          <NativeSelectOption value='usage_sync'>
            {t('Usage sync')}
          </NativeSelectOption>
          <NativeSelectOption value='man_usage_sync'>
            {t('Batch usage sync')}
          </NativeSelectOption>
        </NativeSelect>
      </LogsFilterField>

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
        <NativeSelect
          aria-label={t('Record source')}
          className='w-full'
          value={draft.sourceTable}
          onChange={(e) => applyImmediate({ sourceTable: e.target.value })}
        >
          <NativeSelectOption value=''>{t('All sources')}</NativeSelectOption>
          <NativeSelectOption value='dispatch'>
            {t('Active')}
          </NativeSelectOption>
          <NativeSelectOption value='dispatch_history'>
            {t('Historical')}
          </NativeSelectOption>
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

      {!ownScope && (
        <LogsFilterField>
          <LogsFilterInput
            aria-label={t('Sync batch ID')}
            placeholder={t('Sync batch ID')}
            value={draft.syncLogId}
            onChange={(e) =>
              setDraft((prev) => ({ ...prev, syncLogId: e.target.value }))
            }
            onKeyDown={(e) => {
              if (e.key === 'Enter') applySearch()
            }}
          />
        </LogsFilterField>
      )}

      <LogsFilterField wide>
        <LogsFilterInput
          aria-label={t('Search channel, group, or reason')}
          placeholder={t('Search channel, group, or reason')}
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
        <span className='text-muted-foreground'>
          {t('Synced usage delta')}:
        </span>
        <span className='text-primary font-mono font-medium'>
          {formatDeltaQuota(summary.total_delta_quota)}
        </span>
      </div>
      <div className='flex items-center gap-1.5'>
        <span className='text-muted-foreground'>{t('Marked disabled')}:</span>
        <span className='font-mono font-medium'>
          {formatNumber(summary.dead_count, locale)}
        </span>
      </div>
      <div className='flex items-center gap-1.5'>
        <span className='text-muted-foreground'>{t('Fetch failed')}:</span>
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

  return (
    <div className='flex h-full min-h-0 flex-col'>
      <DataTablePage
        table={table}
        columns={columns}
        isLoading={query.isPending && !invalidRange}
        isFetching={query.isFetching}
        emptyTitle={
          query.isError ? t('Failed to load sync logs') : t('No sync logs yet')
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
              defaultAdvancedOpen={Boolean(normalizedInitialChannelId)}
              hasActiveFilters={hasActiveFilters}
              searchLoading={query.isFetching}
              onSearch={applySearch}
              onReset={resetFilters}
              actionEnd={
                <>
                  <SyncStatusGuidePopover mode='channels' />
                  <Button
                    type='button'
                    variant='outline'
                    disabled={query.isFetching || invalidRange}
                    onClick={() => void query.refetch()}
                  >
                    {t('Refresh')}
                  </Button>
                </>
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
                  <span>{t('Failed to load sync logs')}</span>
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
        title={t('Downstream channel sync details')}
        description={
          selected
            ? `${selected.downstream} · #${formatNumber(selected.remote_channel_id, locale)} · ${formatUnixTime(selected.synced_at, locale)}`
            : undefined
        }
        footer={
          <div className='flex justify-end gap-2'>
            {selected && !ownScope && (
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
                  #{formatNumber(selected.remote_channel_id, locale)}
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
                  {selected.downstream} / {selected.downstream_group || '-'}
                </span>
              </div>
              <div>
                <span className='text-muted-foreground'>
                  {t('Usage delta')}:{' '}
                </span>
                <span className='font-mono'>
                  {formatDeltaQuota(selected.delta_quota)} (
                  {selected.prev_used_quota !== null
                    ? formatLogQuota(selected.prev_used_quota)
                    : '-'}{' '}
                  →{' '}
                  {selected.used_quota !== null
                    ? formatLogQuota(selected.used_quota)
                    : '-'}
                  )
                </span>
              </div>
              <div>
                <span className='text-muted-foreground'>{t('Ban time')}: </span>
                <span className='font-mono'>
                  {formatUnixTime(selected.ban_time, locale)}
                </span>
              </div>
              {selected.sync_log_id !== undefined && (
                <div>
                  <span className='text-muted-foreground'>
                    {t('Sync batch ID')}:{' '}
                  </span>
                  <span className='font-mono'>
                    #{formatNumber(selected.sync_log_id, locale)}
                  </span>
                </div>
              )}
            </div>
            {selected.error_message && (
              <div className='bg-destructive/10 text-destructive rounded-md p-2.5'>
                {ownScope ? t(selected.error_message) : selected.error_message}
              </div>
            )}
            {selected.ban_reason && (
              <div className='bg-muted rounded-md p-2.5 break-all'>
                {selected.ban_reason}
              </div>
            )}
            {!ownScope && (
              <pre className='bg-muted max-h-96 overflow-auto rounded-md p-3 font-mono text-xs'>
                {selectedJSON}
              </pre>
            )}
          </div>
        )}
      </Dialog>
    </div>
  )
}
