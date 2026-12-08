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
import type { Table } from '@tanstack/react-table'
import { useTranslation } from 'react-i18next'

import { Combobox } from '@/components/ui/combobox'
import { ROLE } from '@/lib/roles'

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
import type { AuditFilters, AuditLog } from '../api'
import { AUDIT_SEVERITY_FILTER_OPTIONS } from '../lib/audit-severity'

function AuditFilterSelect(props: {
  label: string
  value: string
  options: { value: string; label: string; disabled?: boolean }[]
  onChange: (value: string) => void
}) {
  return (
    <LogsFilterField>
      <Combobox
        options={props.options}
        value={props.value}
        onValueChange={(value) => {
          if (value !== null) props.onChange(value)
        }}
        aria-label={props.label}
        className='w-full'
      />
    </LogsFilterField>
  )
}

export function AuditLogFilterBar(props: {
  table: Table<AuditLog>
  filters: AuditFilters
  defaultTimeRange: Pick<AuditFilters, 'start_timestamp' | 'end_timestamp'>
  defaultSeverity?: string
  creatorUsernames?: string[]
  creatorParents?: Record<string, string>
  onChange: (patch: Partial<AuditFilters>) => void
  scope: 'all' | 'self'
  accessOnly?: boolean
  categoryMode: string
  defaultCategoryMode: string
  onCategoryModeChange: (value: string) => void
  tokenScope: string
  defaultTokenScope: string
  currentTokenRef?: string
  onTokenScopeChange: (value: string) => void
  isFetching: boolean
  onSearch: () => void
  onReset: () => void
}) {
  const { t } = useTranslation()
  const {
    primaryOptions: primaryVendorOptions,
    secondaryOptions: secondaryVendorOptions,
  } = buildVendorFilterOptions({
    creatorUsernames: props.creatorUsernames,
    creatorParents: props.creatorParents,
    selectedPrimary: props.filters.creator_parent_username,
    selectedSecondary: props.filters.creator_username,
  })
  const dateFilter = (
    <LogsFilterField wide>
      <CompactDateTimeRangePicker
        start={
          props.filters.start_timestamp === undefined
            ? undefined
            : new Date(props.filters.start_timestamp * 1000)
        }
        end={
          props.filters.end_timestamp === undefined
            ? undefined
            : new Date(props.filters.end_timestamp * 1000)
        }
        onChange={({ start, end }) =>
          props.onChange({
            start_timestamp: start
              ? Math.floor(start.getTime() / 1000)
              : undefined,
            end_timestamp: end ? Math.floor(end.getTime() / 1000) : undefined,
          })
        }
      />
    </LogsFilterField>
  )
  const mainFilters = (
    <>
      {props.accessOnly ? (
        <AuditFilterSelect
          label={t('Token scope')}
          value={props.tokenScope}
          options={[
            { value: 'all', label: t('All tokens') },
            {
              value: 'current',
              label: t('Current token'),
              disabled: !props.currentTokenRef,
            },
            {
              value: 'historical',
              label: t('Historical tokens'),
              disabled: props.currentTokenRef === undefined,
            },
          ]}
          onChange={props.onTokenScopeChange}
        />
      ) : (
        <AuditFilterSelect
          label={t('Category')}
          value={props.categoryMode}
          options={[
            { value: 'core', label: t('Core audit') },
            { value: 'all', label: t('All categories') },
            { value: 'login', label: t('Login') },
            { value: 'security', label: t('Account security') },
            { value: 'operation', label: t('Operation audit') },
            { value: 'access_token', label: t('Access token calls') },
          ]}
          onChange={props.onCategoryModeChange}
        />
      )}
      <AuditFilterSelect
        label={t('Severity')}
        value={props.filters.severity ?? 'all'}
        options={AUDIT_SEVERITY_FILTER_OPTIONS.map((option) => ({
          value: option.value,
          label: t(option.labelKey),
        }))}
        onChange={(value) =>
          props.onChange({ severity: value === 'all' ? undefined : value })
        }
      />
      <AuditFilterSelect
        label={t('Result')}
        value={props.filters.success ?? 'all'}
        options={[
          { value: 'all', label: t('All results') },
          { value: 'true', label: t('Success') },
          { value: 'false', label: t('Failed') },
        ]}
        onChange={(value) =>
          props.onChange({ success: value === 'all' ? undefined : value })
        }
      />
      {props.scope === 'all' && !props.accessOnly && (
        <>
          <AuditFilterSelect
            label={t('Primary vendor')}
            value={props.filters.creator_parent_username ?? 'all'}
            options={[
              { value: 'all', label: t('All primary vendors') },
              ...primaryVendorOptions,
            ]}
            onChange={(value) => {
              const nextPrimary = value === 'all' ? undefined : value
              const clearSecondary = shouldClearSecondaryVendor(
                nextPrimary ?? '',
                props.filters.creator_username ?? '',
                props.creatorParents
              )
              props.onChange({
                creator_parent_username: nextPrimary,
                ...(clearSecondary ? { creator_username: undefined } : {}),
              })
            }}
          />
          <AuditFilterSelect
            label={t('Secondary vendor')}
            value={props.filters.creator_username ?? 'all'}
            options={[
              { value: 'all', label: t('All secondary vendors') },
              ...secondaryVendorOptions,
            ]}
            onChange={(value) =>
              props.onChange({
                creator_username: value === 'all' ? undefined : value,
              })
            }
          />
        </>
      )}
    </>
  )
  const advancedFilters =
    !props.accessOnly || props.scope === 'all' ? (
      <>
        {!props.accessOnly && (
          <>
            <LogsFilterField>
              <LogsFilterInput
                aria-label={t('Token identifier')}
                placeholder={t('Token identifier')}
                value={props.filters.token_ref ?? ''}
                onChange={(event) =>
                  props.onChange({ token_ref: event.target.value || undefined })
                }
              />
            </LogsFilterField>
            <LogsFilterField>
              <LogsFilterInput
                aria-label={t('Request ID')}
                placeholder={t('Request ID')}
                value={props.filters.request_id ?? ''}
                onChange={(event) =>
                  props.onChange({
                    request_id: event.target.value || undefined,
                  })
                }
              />
            </LogsFilterField>
          </>
        )}
        {props.scope === 'all' && (
          <LogsFilterField>
            <LogsFilterInput
              aria-label={t('Username')}
              placeholder={t('Username')}
              value={props.filters.username ?? ''}
              onChange={(event) =>
                props.onChange({ username: event.target.value || undefined })
              }
            />
          </LogsFilterField>
        )}
        {props.scope === 'all' && !props.accessOnly && (
          <AuditFilterSelect
            label={t('Operator role')}
            value={props.filters.actor_role ?? 'all'}
            options={[
              { value: 'all', label: t('All roles') },
              { value: String(ROLE.USER), label: t('User') },
              { value: String(ROLE.ADMIN), label: t('Admin') },
              { value: String(ROLE.SUPER_ADMIN), label: t('Root') },
            ]}
            onChange={(value) =>
              props.onChange({
                actor_role: value === 'all' ? undefined : value,
              })
            }
          />
        )}
      </>
    ) : undefined
  const advancedCount = [
    props.filters.token_ref,
    props.filters.request_id,
    props.filters.username,
    props.filters.actor_role,
  ].filter(Boolean).length
  const filterCount =
    advancedCount +
    [
      props.filters.success,
      props.filters.severity !== props.defaultSeverity,
      props.filters.creator_parent_username,
      props.filters.creator_username,
      !props.accessOnly && props.categoryMode !== props.defaultCategoryMode,
      props.tokenScope !== props.defaultTokenScope,
    ].filter(Boolean).length
  const hasFilters =
    filterCount > 0 ||
    props.filters.start_timestamp !== props.defaultTimeRange.start_timestamp ||
    props.filters.end_timestamp !== props.defaultTimeRange.end_timestamp
  return (
    <LogsFilterToolbar
      table={props.table}
      primaryFilters={
        <>
          {dateFilter}
          {mainFilters}
        </>
      }
      advancedFilters={advancedFilters}
      mobilePinnedFilters={dateFilter}
      mobileFilters={
        <>
          {mainFilters}
          {advancedFilters}
        </>
      }
      mobileFilterCount={filterCount}
      advancedFilterCount={advancedCount}
      hasActiveFilters={hasFilters}
      hasAdvancedActiveFilters={advancedCount > 0}
      searchLoading={props.isFetching}
      onSearch={props.onSearch}
      onReset={props.onReset}
    />
  )
}
