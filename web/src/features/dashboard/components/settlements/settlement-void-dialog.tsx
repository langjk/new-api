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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { toIntlLocale } from '@/i18n/languages'
import { formatBillingCurrencyFromUSD } from '@/lib/currency'
import { handleServerError } from '@/lib/handle-server-error'
import { createServerError } from '@/lib/server-error-message'

import {
  voidAccountSettlement,
  type AccountSettlementRecord,
} from '../../api'

export interface SettlementVoidDialogProps {
  record: AccountSettlementRecord | null
  quotaPerUnit: number
  onClose: () => void
}

export function SettlementVoidDialog(props: SettlementVoidDialogProps) {
  const { t, i18n } = useTranslation()
  const queryClient = useQueryClient()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [reason, setReason] = useState('')

  useEffect(() => {
    if (props.record) {
      setReason('')
    }
  }, [props.record])

  const mutation = useMutation({
    mutationFn: async () => {
      if (!props.record) return null
      const res = await voidAccountSettlement(props.record.id, {
        reason: reason.trim(),
      })
      if (!res.success) {
        throw createServerError(res, t('Failed to void settlement record'))
      }
      return res
    },
    meta: { errorToast: false },
    onSuccess: () => {
      toast.success(t('Settlement record voided'))
      void queryClient.invalidateQueries({ queryKey: ['account-settlements'] })
      void queryClient.invalidateQueries({ queryKey: ['channel-usage-totals'] })
      props.onClose()
    },
    onError: (error) => {
      handleServerError(error, t('Failed to void settlement record'))
    },
  })

  const formattedAmount = props.record
    ? formatBillingCurrencyFromUSD(props.record.quota / props.quotaPerUnit, {
        locale,
        abbreviate: false,
        digitsLarge: 6,
        digitsSmall: 6,
      })
    : ''
  const formattedTime = props.record
    ? new Date(props.record.settled_at * 1000).toLocaleString(locale)
    : ''

  return (
    <ConfirmDialog
      open={Boolean(props.record)}
      onOpenChange={(open) => {
        if (!open && !mutation.isPending) {
          props.onClose()
        }
      }}
      destructive
      isLoading={mutation.isPending}
      title={t('Void settlement record')}
      desc={
        props.record
          ? t(
              'Voiding excludes this {{amount}} settlement ({{time}}) for {{account}} from settled totals while keeping it in the audit trail.',
              {
                amount: formattedAmount,
                time: formattedTime,
                account:
                  props.record.display_name ||
                  props.record.username ||
                  `ID ${props.record.user_id}`,
              }
            )
          : ''
      }
      confirmText={t('Confirm void')}
      handleConfirm={() => mutation.mutate()}
    >
      <div className='space-y-1.5'>
        <Label htmlFor='settlement-void-reason'>
          {t('Void reason')} ({t('Optional')})
        </Label>
        <Textarea
          id='settlement-void-reason'
          rows={3}
          maxLength={500}
          placeholder={t('Explain why this settlement record is being voided')}
          value={reason}
          onChange={(event) => setReason(event.target.value)}
        />
      </div>
    </ConfirmDialog>
  )
}
