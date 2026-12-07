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
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { StatusBadge } from '@/components/status-badge'
import { USER_STATUSES } from '@/features/users/constants'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber, formatTimestampToDate } from '@/lib/format'

import type { SubAccount, SubAccountManageAction } from '../types'
import { SubAccountRowActions } from './sub-account-row-actions'

type SubAccountsTableProps = {
  items: SubAccount[]
  pending: boolean
  verificationActive: boolean
  onEdit: (account: SubAccount) => void
  onManage: (
    account: SubAccount,
    action: SubAccountManageAction
  ) => Promise<boolean>
}

export function SubAccountsTable(props: SubAccountsTableProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const { pending, verificationActive, onEdit, onManage } = props

  const columns = useMemo<StaticDataTableColumn<SubAccount>[]>(
    () => [
      {
        id: 'username',
        header: t('Username'),
        cell: (account) => (
          <div className='min-w-0'>
            <div className='truncate font-medium'>{account.username}</div>
            {account.display_name &&
            account.display_name !== account.username ? (
              <div className='text-muted-foreground truncate text-xs'>
                {account.display_name}
              </div>
            ) : null}
          </div>
        ),
      },
      {
        id: 'status',
        header: t('Status'),
        cell: (account) => {
          const status =
            USER_STATUSES[account.status as keyof typeof USER_STATUSES]
          return (
            <div className='flex flex-wrap items-center gap-1'>
              {status ? (
                <StatusBadge
                  label={t(status.labelKey)}
                  variant={status.variant}
                  copyable={false}
                />
              ) : null}
              {account.must_change_password ? (
                <StatusBadge
                  label={t('Password change pending')}
                  variant='warning'
                  copyable={false}
                />
              ) : null}
            </div>
          )
        },
      },
      {
        id: 'channels',
        header: t('Channels'),
        className: 'text-right',
        cellClassName: 'text-right tabular-nums',
        cell: (account) => formatNumber(account.channel_count, locale),
      },
      {
        id: 'remark',
        header: t('Remark'),
        cell: (account) => account.remark || '-',
      },
      {
        id: 'last_login_at',
        header: t('Last sign-in'),
        cell: (account) =>
          account.last_login_at
            ? formatTimestampToDate(account.last_login_at)
            : t('Never'),
      },
      {
        id: 'created_at',
        header: t('Created'),
        cell: (account) => formatTimestampToDate(account.created_at),
      },
      {
        id: 'actions',
        header: <span className='sr-only'>{t('Actions')}</span>,
        className: 'w-24',
        cell: (account) => (
          <SubAccountRowActions
            account={account}
            pending={pending}
            verificationActive={verificationActive}
            onEdit={onEdit}
            onManage={onManage}
          />
        ),
      },
    ],
    [t, locale, pending, verificationActive, onEdit, onManage]
  )

  return (
    <StaticDataTable
      columns={columns}
      data={props.items}
      getRowKey={(account) => account.id}
      emptyContent={t('No sub-accounts yet')}
    />
  )
}
