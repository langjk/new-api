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
import {
  Ban,
  CheckCircle2,
  Coins,
  Pencil,
  Plus,
  Receipt,
  Wallet,
} from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { toIntlLocale } from '@/i18n/languages'
import { formatBillingCurrencyFromUSD } from '@/lib/currency'
import { createServerError } from '@/lib/server-error-message'

import {
  getAccountSettlements,
  type AccountSettlementAccountOption,
  type AccountSettlementQueryParams,
  type AccountSettlementRecord,
  type AccountSettlementStatus,
} from '../../api'
import {
  DEFAULT_DASHBOARD_CHART_PREFERENCES,
  EMPTY_DASHBOARD_FILTERS,
} from '../../constants'
import type { DashboardFilters } from '../../types'
import { ModelsFilter } from '../models/models-filter-dialog'
import { DashboardGuide } from '../ui/dashboard-guide'
import { StatCard } from '../ui/stat-card'
import { SettlementFormDialog } from './settlement-form-dialog'
import { SettlementVoidDialog } from './settlement-void-dialog'

const PAGE_SIZE = 20

export interface SettlementRecordsDashboardProps {
  initialUserId?: number
}

function formatAccountOptionLabel(
  account: AccountSettlementAccountOption
): string {
  const name = account.display_name || account.username || `#${account.user_id}`
  return account.display_name &&
    account.username &&
    account.display_name !== account.username
    ? `${name} (${account.username} · ID ${account.user_id})`
    : `${name} · ID ${account.user_id}`
}

export function SettlementRecordsDashboard(
  props: SettlementRecordsDashboardProps
) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)

  const [selectedUserId, setSelectedUserId] = useState<string>(
    props.initialUserId ? String(props.initialUserId) : 'all'
  )
  const [statusFilter, setStatusFilter] = useState<
    'all' | AccountSettlementStatus
  >('all')
  const [timeFilters, setTimeFilters] = useState<DashboardFilters>(
    EMPTY_DASHBOARD_FILTERS
  )
  const [keyword, setKeyword] = useState('')
  const [page, setPage] = useState(1)

  const [createOpen, setCreateOpen] = useState(false)
  const [editingRecord, setEditingRecord] =
    useState<AccountSettlementRecord | null>(null)
  const [voidingRecord, setVoidingRecord] =
    useState<AccountSettlementRecord | null>(null)

  useEffect(() => {
    if (props.initialUserId) {
      setSelectedUserId(String(props.initialUserId))
      setPage(1)
    }
  }, [props.initialUserId])

  const queryParams = useMemo<AccountSettlementQueryParams>(() => {
    const params: AccountSettlementQueryParams = {
      page,
      page_size: PAGE_SIZE,
    }
    if (selectedUserId !== 'all') {
      const uid = Number(selectedUserId)
      if (Number.isInteger(uid) && uid > 0) {
        params.user_id = uid
      }
    }
    if (statusFilter !== 'all') {
      params.status = statusFilter
    }
    if (timeFilters.start_timestamp && timeFilters.end_timestamp) {
      params.start_timestamp = Math.floor(
        timeFilters.start_timestamp.getTime() / 1000
      )
      params.end_timestamp = Math.floor(
        timeFilters.end_timestamp.getTime() / 1000
      )
    }
    const trimmedKeyword = keyword.trim()
    if (trimmedKeyword) {
      params.keyword = trimmedKeyword
    }
    return params
  }, [selectedUserId, statusFilter, timeFilters, keyword, page])

  const query = useQuery({
    queryKey: ['account-settlements', queryParams],
    queryFn: async ({ signal }) => {
      const response = await getAccountSettlements(queryParams, signal)
      if (!response.success || !response.data) {
        throw createServerError(
          response,
          t('Failed to load settlement records')
        )
      }
      return response
    },
    meta: { errorToast: false },
  })

  if (query.isPending) return <LoadingState />
  if (query.isError || !query.data.data) {
    return (
      <ErrorState
        title={t('Failed to load settlement records')}
        onRetry={() => {
          void query.refetch()
        }}
      />
    )
  }

  const data = query.data.data
  const quotaPerUnit = query.data.quota_per_unit || 500000
  const money = (quota: number) =>
    formatBillingCurrencyFromUSD(quota / quotaPerUnit, {
      locale,
      abbreviate: false,
      digitsLarge: 6,
      digitsSmall: 6,
    })
  const stamp = (value: number) =>
    value ? new Date(value * 1000).toLocaleString(locale) : '—'

  const selectedAccount =
    selectedUserId === 'all'
      ? null
      : (data.accounts.find((a) => String(a.user_id) === selectedUserId) ??
        null)

  const hasActiveFilters =
    selectedUserId !== 'all' ||
    statusFilter !== 'all' ||
    Boolean(timeFilters.start_timestamp && timeFilters.end_timestamp) ||
    keyword.trim() !== ''

  const totalPages = Math.max(1, Math.ceil(data.total / data.page_size))

  let statusFilterLabel = t('All statuses')
  if (statusFilter === 'active') {
    statusFilterLabel = t('Active')
  } else if (statusFilter === 'voided') {
    statusFilterLabel = t('Voided')
  }

  return (
    <div className='min-w-0 space-y-4'>
      <div className='flex flex-wrap items-start justify-between gap-2'>
        <DashboardGuide
          className='flex-1'
          summary={t(
            'Manual payout ledger reconciled against all-time cumulative channel consumption. Original consumption counters are never altered.'
          )}
          items={[
            {
              title: t('Cumulative consumption'),
              description: t(
                'Read directly from the all-time channel usage ledger for the selected account (or all visible accounts). Always starts from account creation.'
              ),
            },
            {
              title: t('Active vs Voided records'),
              description: t(
                'Only active records count toward Settled balance. Voided records remain visible for audit trail but are excluded from totals.'
              ),
            },
            {
              title: t('Unsettled formula'),
              description: t(
                'Unsettled = Cumulative consumption minus active settled payouts. A negative balance indicates payouts exceed current synced consumption.'
              ),
            },
          ]}
        />
        {data.can_manage && (
          <Button
            onClick={() => {
              setEditingRecord(null)
              setCreateOpen(true)
            }}
          >
            <Plus className='mr-1.5 size-4' aria-hidden='true' />
            {t('Record settlement')}
          </Button>
        )}
      </div>

      <div className='grid gap-3 sm:grid-cols-3'>
        <div className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t('Cumulative consumption')}
            tooltip={t(
              'All-time synchronized channel consumption from account start for the selected account scope.'
            )}
            icon={Coins}
            value={money(data.summary.total_consumed_quota)}
            description={
              selectedAccount
                ? formatAccountOptionLabel(selectedAccount)
                : t('All visible accounts')
            }
          />
        </div>
        <div className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t('Settled balance')}
            tooltip={t(
              'Total amount of active manual settlement records for the selected account scope (voided records excluded).'
            )}
            icon={CheckCircle2}
            tone='accent-2'
            value={money(data.summary.total_settled_quota)}
            description={t('{{count}} active records in current view', {
              count: data.summary.filtered_active_count,
            })}
          />
        </div>
        <div className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t('Unsettled')}
            tooltip={t(
              'Cumulative consumption minus active settled balance. Updates automatically as new channel consumption syncs or payouts are recorded.'
            )}
            icon={Wallet}
            tone='accent-3'
            value={money(data.summary.total_unsettled_quota)}
            description={
              data.summary.total_unsettled_quota < 0
                ? t('Settled amount exceeds cumulative consumption')
                : t('Cumulative consumption minus active settlements')
            }
          />
        </div>
      </div>

      <div className='flex flex-wrap items-center gap-2'>
        <Select
          value={selectedUserId}
          onValueChange={(val) => {
            setSelectedUserId(val ?? 'all')
            setPage(1)
          }}
        >
          <SelectTrigger
            className='w-full sm:w-64'
            aria-label={t('Filter by account')}
          >
            <SelectValue placeholder={t('All accounts')}>
              {selectedAccount
                ? formatAccountOptionLabel(selectedAccount)
                : t('All accounts')}
            </SelectValue>
          </SelectTrigger>
          <SelectContent alignItemWithTrigger={false}>
            <SelectGroup>
              <SelectItem value='all'>{t('All accounts')}</SelectItem>
              {data.accounts.map((account) => (
                <SelectItem
                  key={account.user_id}
                  value={String(account.user_id)}
                >
                  {formatAccountOptionLabel(account)}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>

        <Select
          value={statusFilter}
          onValueChange={(val) => {
            setStatusFilter(
              (val as 'all' | AccountSettlementStatus) ?? 'all'
            )
            setPage(1)
          }}
        >
          <SelectTrigger
            className='w-full sm:w-40'
            aria-label={t('Filter by status')}
          >
            <SelectValue placeholder={t('All statuses')}>
              {statusFilterLabel}
            </SelectValue>
          </SelectTrigger>
          <SelectContent alignItemWithTrigger={false}>
            <SelectGroup>
              <SelectItem value='all'>{t('All statuses')}</SelectItem>
              <SelectItem value='active'>{t('Active')}</SelectItem>
              <SelectItem value='voided'>{t('Voided')}</SelectItem>
            </SelectGroup>
          </SelectContent>
        </Select>

        <ModelsFilter
          preferences={DEFAULT_DASHBOARD_CHART_PREFERENCES}
          currentFilters={timeFilters}
          onFilterChange={(next) => {
            setTimeFilters(next)
            setPage(1)
          }}
          onReset={() => {
            setTimeFilters(EMPTY_DASHBOARD_FILTERS)
            setPage(1)
          }}
          timeOnly
          maxRangeDays={0}
          titleKey='Settlement time range'
          descriptionKey='Filter settlement records by settlement time.'
        />

        <Input
          aria-label={t('Search account or remark')}
          placeholder={t('Search account or remark')}
          value={keyword}
          onChange={(event) => {
            setKeyword(event.target.value)
            setPage(1)
          }}
          className='w-full sm:max-w-xs'
        />

        {hasActiveFilters && (
          <Button
            variant='outline'
            onClick={() => {
              setSelectedUserId('all')
              setStatusFilter('all')
              setTimeFilters(EMPTY_DASHBOARD_FILTERS)
              setKeyword('')
              setPage(1)
            }}
          >
            {t('Reset')}
          </Button>
        )}

        <Button
          variant='ghost'
          disabled={query.isFetching}
          onClick={() => {
            void query.refetch()
          }}
        >
          {t('Refresh')}
        </Button>
      </div>

      {hasActiveFilters && (
        <div
          role='status'
          className='text-muted-foreground flex flex-wrap items-center gap-x-4 gap-y-1 text-sm'
        >
          <span>
            {t('Filtered active settled subtotal')}:{' '}
            <strong className='text-foreground tabular-nums'>
              {money(data.summary.filtered_active_quota)}
            </strong>
          </span>
          <span>
            {t('Active')}: {data.summary.filtered_active_count}
          </span>
          <span>
            {t('Voided')}: {data.summary.filtered_voided_count}
          </span>
        </div>
      )}

      <StaticDataTable
        data={data.items}
        getRowKey={(row) => row.id}
        tableProps={{ 'aria-label': t('Settlement records') }}
        tableClassName='min-w-[780px]'
        emptyContent={
          <EmptyState
            icon={Receipt}
            title={t('No settlement records yet')}
            description={
              data.can_manage
                ? t(
                    'Click "Record settlement" to log an account payout and reconcile unsettled consumption.'
                  )
                : t(
                    'Settlement records entered by the administrator will appear here.'
                  )
            }
          />
        }
        columns={[
          {
            id: 'settled_at',
            header: t('Settlement time'),
            cellClassName: 'whitespace-nowrap tabular-nums',
            cell: (row) => (
              <div>
                <p className='font-medium'>{stamp(row.settled_at)}</p>
                <p className='text-muted-foreground text-xs'>#{row.id}</p>
              </div>
            ),
          },
          {
            id: 'account',
            header: t('Account'),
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
              return (
                <div className='max-w-xs break-all'>
                  <p className='font-medium'>
                    {row.display_name || row.username || t('Unknown')}
                  </p>
                  <p className='text-muted-foreground text-xs'>
                    {row.username} · ID {row.user_id}
                    {parentRelation ? ` · ${parentRelation}` : null}
                  </p>
                </div>
              )
            },
          },
          {
            id: 'amount',
            header: t('Settlement amount'),
            className: 'text-right',
            cellClassName: 'text-right whitespace-nowrap tabular-nums',
            cell: (row) => (
              <span
                className={
                  row.status === 'voided'
                    ? 'text-muted-foreground line-through'
                    : 'font-medium'
                }
              >
                {money(row.quota)}
              </span>
            ),
          },
          {
            id: 'status',
            header: t('Status'),
            cellClassName: 'whitespace-nowrap',
            cell: (row) => (
              <StatusBadge
                variant={row.status === 'active' ? 'success' : 'neutral'}
              >
                {t(row.status === 'active' ? 'Active' : 'Voided')}
              </StatusBadge>
            ),
          },
          {
            id: 'remark',
            header: t('Remark'),
            cell: (row) => (
              <div className='max-w-xs space-y-0.5 text-sm break-words'>
                <p>{row.remark || '—'}</p>
                {row.status === 'voided' && (
                  <p className='text-muted-foreground text-xs'>
                    {t('Voided')}: {stamp(row.voided_at)}
                    {row.voided_by_username
                      ? ` · ${row.voided_by_username}`
                      : ''}
                    {row.void_reason ? ` · ${row.void_reason}` : ''}
                  </p>
                )}
              </div>
            ),
          },
          {
            id: 'operator',
            header: t('Recorded by'),
            cellClassName: 'whitespace-nowrap',
            cell: (row) => (
              <div className='text-xs'>
                <p className='text-sm font-medium'>
                  {row.operator_username || `ID ${row.operator_id}`}
                </p>
                <p className='text-muted-foreground'>{stamp(row.created_at)}</p>
              </div>
            ),
          },
          ...(data.can_manage
            ? [
                {
                  id: 'actions',
                  header: t('Actions'),
                  className: 'text-right',
                  cellClassName: 'text-right whitespace-nowrap',
                  cell: (row: AccountSettlementRecord) =>
                    row.status === 'active' ? (
                      <div className='inline-flex items-center justify-end gap-1'>
                        <Button
                          type='button'
                          variant='ghost'
                          size='sm'
                          onClick={() => {
                            setEditingRecord(row)
                            setCreateOpen(true)
                          }}
                        >
                          <Pencil className='mr-1 size-3.5' aria-hidden='true' />
                          {t('Edit')}
                        </Button>
                        <Button
                          type='button'
                          variant='ghost'
                          size='sm'
                          className='text-destructive hover:text-destructive'
                          onClick={() => setVoidingRecord(row)}
                        >
                          <Ban className='mr-1 size-3.5' aria-hidden='true' />
                          {t('Void')}
                        </Button>
                      </div>
                    ) : (
                      <span className='text-muted-foreground text-xs'>—</span>
                    ),
                },
              ]
            : []),
        ]}
      />

      {data.total > data.page_size && (
        <div className='flex flex-wrap items-center justify-between gap-2 text-sm'>
          <p className='text-muted-foreground tabular-nums'>
            {t('Page {{page}} of {{totalPages}} ({{total}} records)', {
              page: data.page,
              totalPages,
              total: data.total,
            })}
          </p>
          <div className='flex items-center gap-2'>
            <Button
              type='button'
              variant='outline'
              size='sm'
              disabled={page <= 1}
              onClick={() => setPage((p) => Math.max(1, p - 1))}
            >
              {t('Previous')}
            </Button>
            <Button
              type='button'
              variant='outline'
              size='sm'
              disabled={page >= totalPages}
              onClick={() => setPage((p) => Math.min(totalPages, p + 1))}
            >
              {t('Next')}
            </Button>
          </div>
        </div>
      )}

      {data.can_manage && (
        <>
          <SettlementFormDialog
            open={createOpen}
            onOpenChange={(nextOpen) => {
              setCreateOpen(nextOpen)
              if (!nextOpen) {
                setEditingRecord(null)
              }
            }}
            quotaPerUnit={quotaPerUnit}
            editingRecord={editingRecord}
            accounts={data.accounts}
            presetAccount={selectedAccount}
          />
          <SettlementVoidDialog
            record={voidingRecord}
            quotaPerUnit={quotaPerUnit}
            onClose={() => setVoidingRecord(null)}
          />
        </>
      )}
    </div>
  )
}
