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
import { Plus } from 'lucide-react'
import { useCallback, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { SecureVerificationDialog } from '@/features/auth/secure-verification'

import { SubAccountFormDialog } from './components/sub-account-form-dialog'
import { SubAccountPasswordDialog } from './components/sub-account-password-dialog'
import { SubAccountsTable } from './components/sub-accounts-table'
import { useSubAccounts } from './hooks/use-sub-accounts'
import type { SubAccountFormValues } from './lib/sub-account-form'
import type { SubAccount } from './types'

type FormTarget = { mode: 'create' } | { mode: 'edit'; account: SubAccount }

export function SubAccounts() {
  const { t } = useTranslation()
  const subAccounts = useSubAccounts()
  const [formTarget, setFormTarget] = useState<FormTarget | null>(null)
  const data = subAccounts.list.data
  const atLimit = !!data && data.items.length >= data.limit
  const update = subAccounts.update
  const create = subAccounts.create

  const openEdit = useCallback(
    (account: SubAccount) => setFormTarget({ mode: 'edit', account }),
    []
  )
  const submitForm = async (values: SubAccountFormValues) => {
    if (formTarget?.mode === 'edit') {
      return update(formTarget.account.id, {
        display_name: values.display_name,
        remark: values.remark,
      })
    }
    return create(values)
  }

  let content: React.ReactNode
  if (subAccounts.list.isPending) {
    content = <LoadingState className='min-h-40' />
  } else if (subAccounts.list.isError || !data) {
    content = (
      <ErrorState
        className='min-h-40'
        title={t('Failed to load sub-accounts')}
        onRetry={() => void subAccounts.list.refetch()}
      />
    )
  } else {
    content = (
      <div className='space-y-3'>
        <div className='text-muted-foreground flex flex-wrap items-baseline justify-between gap-2 text-sm'>
          <p>
            {t(
              'Sub-accounts upload channels under your account. You can view their channels and usage, and enable or disable their channels.'
            )}
          </p>
          <p className='tabular-nums'>
            {t('{{count}} of {{limit}} sub-accounts used', {
              count: data.items.length,
              limit: data.limit,
            })}
          </p>
        </div>
        <SubAccountsTable
          items={data.items}
          pending={subAccounts.pending}
          verificationActive={subAccounts.verificationActive}
          onEdit={openEdit}
          onManage={subAccounts.manage}
        />
      </div>
    )
  }

  return (
    <>
      <SectionPageLayout>
        <SectionPageLayout.Title>{t('Sub-accounts')}</SectionPageLayout.Title>
        <SectionPageLayout.Actions>
          <Button
            disabled={!data || atLimit || subAccounts.pending}
            onClick={() => setFormTarget({ mode: 'create' })}
          >
            <Plus />
            {t('Create sub-account')}
          </Button>
        </SectionPageLayout.Actions>
        <SectionPageLayout.Content>{content}</SectionPageLayout.Content>
      </SectionPageLayout>

      {formTarget ? (
        <SubAccountFormDialog
          account={formTarget.mode === 'edit' ? formTarget.account : undefined}
          hidden={subAccounts.verificationActive}
          pending={subAccounts.pending}
          onClose={() => setFormTarget(null)}
          onSubmit={submitForm}
        />
      ) : null}
      {subAccounts.credential ? (
        <SubAccountPasswordDialog
          credential={subAccounts.credential}
          onClose={subAccounts.clearCredential}
        />
      ) : null}
      <SecureVerificationDialog {...subAccounts.verificationDialogProps} />
    </>
  )
}
