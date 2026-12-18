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
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { DateTimePicker } from '@/components/datetime-picker'
import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Textarea } from '@/components/ui/textarea'
import { toIntlLocale } from '@/i18n/languages'
import { formatBillingCurrencyFromUSD } from '@/lib/currency'
import { handleServerError } from '@/lib/handle-server-error'
import { createServerError } from '@/lib/server-error-message'

import {
  createAccountSettlement,
  updateAccountSettlement,
  type AccountSettlementAccountOption,
  type AccountSettlementRecord,
} from '../../api'

const MAX_REMARK_LENGTH = 500

export interface SettlementFormDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  quotaPerUnit: number
  /** When provided, dialog runs in edit mode for this active record. */
  editingRecord?: AccountSettlementRecord | null
  /** Available accounts for creation mode. */
  accounts?: AccountSettlementAccountOption[]
  /** Optional pre-selected account when creating directly from an account row. */
  presetAccount?: AccountSettlementAccountOption | null
  /** When true, the account cannot be changed in creation mode. */
  lockAccount?: boolean
}

function formatQuotaAsUSDInput(quota: number, quotaPerUnit: number): string {
  if (!quota || quota <= 0 || quotaPerUnit <= 0) return ''
  const usd = quota / quotaPerUnit
  return Number(usd.toFixed(6)).toString()
}

function formatAccountLabel(account: AccountSettlementAccountOption): string {
  const name = account.display_name || account.username || `#${account.user_id}`
  return account.display_name && account.username && account.display_name !== account.username
    ? `${name} (${account.username} · ID ${account.user_id})`
    : `${name} · ID ${account.user_id}`
}

export function SettlementFormDialog(props: SettlementFormDialogProps) {
  const { t, i18n } = useTranslation()
  const queryClient = useQueryClient()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)

  const isEdit = Boolean(props.editingRecord)
  const accountOptions = useMemo(() => {
    const list = [...(props.accounts ?? [])]
    if (
      props.presetAccount &&
      !list.some((item) => item.user_id === props.presetAccount?.user_id)
    ) {
      list.unshift(props.presetAccount)
    }
    return list
  }, [props.accounts, props.presetAccount])

  const [selectedUserId, setSelectedUserId] = useState<string>('')
  const [amountInput, setAmountInput] = useState<string>('')
  const [exactQuotaOverride, setExactQuotaOverride] = useState<number | null>(
    null
  )
  const [settledDate, setSettledDate] = useState<Date | undefined>(undefined)
  const [remark, setRemark] = useState<string>('')
  const [fieldError, setFieldError] = useState<string>('')

  useEffect(() => {
    if (!props.open) return
    setFieldError('')
    if (props.editingRecord) {
      setSelectedUserId(String(props.editingRecord.user_id))
      setAmountInput(
        formatQuotaAsUSDInput(props.editingRecord.quota, props.quotaPerUnit)
      )
      setExactQuotaOverride(props.editingRecord.quota)
      setSettledDate(new Date(props.editingRecord.settled_at * 1000))
      setRemark(props.editingRecord.remark ?? '')
      return
    }
    const target = props.presetAccount ?? accountOptions[0] ?? null
    setSelectedUserId(target ? String(target.user_id) : '')
    if (target && target.unsettled_quota > 0) {
      setAmountInput(
        formatQuotaAsUSDInput(target.unsettled_quota, props.quotaPerUnit)
      )
      setExactQuotaOverride(target.unsettled_quota)
    } else {
      setAmountInput('')
      setExactQuotaOverride(null)
    }
    setSettledDate(new Date())
    setRemark('')
  }, [
    props.open,
    props.editingRecord,
    props.presetAccount,
    props.quotaPerUnit,
    accountOptions,
  ])

  const selectedAccount = useMemo(
    () =>
      accountOptions.find(
        (item) => String(item.user_id) === selectedUserId
      ) ?? null,
    [accountOptions, selectedUserId]
  )

  const formatMoney = (quota: number) =>
    formatBillingCurrencyFromUSD(quota / props.quotaPerUnit, {
      locale,
      abbreviate: false,
      digitsLarge: 6,
      digitsSmall: 6,
    })

  const mutation = useMutation({
    mutationFn: async () => {
      const parsedUSD = Number(amountInput.trim())
      if (!Number.isFinite(parsedUSD) || parsedUSD <= 0) {
        throw new Error('INVALID_AMOUNT')
      }
      if (!settledDate || Number.isNaN(settledDate.getTime())) {
        throw new Error('INVALID_TIME')
      }
      const trimmedRemark = remark.trim()
      if (trimmedRemark.length > MAX_REMARK_LENGTH) {
        throw new Error('REMARK_TOO_LONG')
      }
      const settledAt = Math.floor(settledDate.getTime() / 1000)
      const amountPayload =
        exactQuotaOverride && exactQuotaOverride > 0
          ? { quota: exactQuotaOverride }
          : { amount_usd: parsedUSD }

      if (props.editingRecord) {
        const res = await updateAccountSettlement(props.editingRecord.id, {
          ...amountPayload,
          settled_at: settledAt,
          remark: trimmedRemark,
        })
        if (!res.success) {
          throw createServerError(res, t('Failed to update settlement record'))
        }
        return res
      }

      const uid = Number(selectedUserId)
      if (!Number.isInteger(uid) || uid <= 0) {
        throw new Error('MISSING_ACCOUNT')
      }
      const res = await createAccountSettlement({
        user_id: uid,
        ...amountPayload,
        settled_at: settledAt,
        remark: trimmedRemark,
      })
      if (!res.success) {
        throw createServerError(res, t('Failed to create settlement record'))
      }
      return res
    },
    meta: { errorToast: false },
    onSuccess: () => {
      toast.success(
        t(
          props.editingRecord
            ? 'Settlement record updated'
            : 'Settlement record created'
        )
      )
      void queryClient.invalidateQueries({ queryKey: ['account-settlements'] })
      void queryClient.invalidateQueries({ queryKey: ['channel-usage-totals'] })
      props.onOpenChange(false)
    },
    onError: (error) => {
      if (error instanceof Error) {
        if (error.message === 'MISSING_ACCOUNT') {
          setFieldError(t('Please select an account'))
          return
        }
        if (error.message === 'INVALID_AMOUNT') {
          setFieldError(t('Settlement amount must be greater than 0'))
          return
        }
        if (error.message === 'INVALID_TIME') {
          setFieldError(t('Please select a valid settlement time'))
          return
        }
        if (error.message === 'REMARK_TOO_LONG') {
          setFieldError(t('Remark is too long'))
          return
        }
      }
      handleServerError(
        error,
        t(
          props.editingRecord
            ? 'Failed to update settlement record'
            : 'Failed to create settlement record'
        )
      )
    },
  })

  const parsedPreviewUSD = Number(amountInput.trim())
  const hasValidPreview =
    amountInput.trim() !== '' &&
    Number.isFinite(parsedPreviewUSD) &&
    parsedPreviewUSD > 0

  const handleAccountSelect = (value: string | null) => {
    const nextId = value ?? ''
    setSelectedUserId(nextId)
    setFieldError('')
    const nextAccount = accountOptions.find(
      (item) => String(item.user_id) === nextId
    )
    if (nextAccount && nextAccount.unsettled_quota > 0) {
      setAmountInput(
        formatQuotaAsUSDInput(nextAccount.unsettled_quota, props.quotaPerUnit)
      )
      setExactQuotaOverride(nextAccount.unsettled_quota)
    } else {
      setAmountInput('')
      setExactQuotaOverride(null)
    }
  }

  const handleSubmit = (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    setFieldError('')
    mutation.mutate()
  }

  let lockedAccount: {
    user_id: number
    username: string
    display_name: string
  } | null = null
  if (isEdit && props.editingRecord) {
    lockedAccount = props.editingRecord
  } else if (props.lockAccount && selectedAccount) {
    lockedAccount = selectedAccount
  }

  return (
    <Dialog
      open={props.open}
      onOpenChange={(nextOpen) => {
        if (!mutation.isPending) {
          props.onOpenChange(nextOpen)
        }
      }}
      title={t(isEdit ? 'Edit settlement record' : 'Record settlement')}
      description={t(
        isEdit
          ? 'Update the settled amount, time, or remark for this record.'
          : 'Record a settlement payment against an account. Original consumption counters remain unchanged.'
      )}
      contentClassName='sm:max-w-lg'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            disabled={mutation.isPending}
            onClick={() => props.onOpenChange(false)}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='submit'
            form='account-settlement-form'
            disabled={mutation.isPending}
          >
            {t(isEdit ? 'Save changes' : 'Confirm settlement')}
          </Button>
        </>
      }
    >
      <form
        id='account-settlement-form'
        onSubmit={handleSubmit}
        className='space-y-4'
      >
        <div className='space-y-1.5'>
          <Label htmlFor='settlement-account'>{t('Account')}</Label>
          {lockedAccount ? (
            <div className='bg-muted/40 rounded-lg border px-3 py-2 text-sm'>
              <span className='font-medium'>
                {lockedAccount.display_name ||
                  lockedAccount.username ||
                  t('Unknown')}
              </span>
              <span className='text-muted-foreground ml-1.5 text-xs'>
                {lockedAccount.username} · ID {lockedAccount.user_id}
              </span>
            </div>
          ) : (
            <Select
              value={selectedUserId}
              onValueChange={handleAccountSelect}
            >
              <SelectTrigger id='settlement-account' className='w-full'>
                <SelectValue placeholder={t('Select account')}>
                  {selectedAccount
                    ? formatAccountLabel(selectedAccount)
                    : t('Select account')}
                </SelectValue>
              </SelectTrigger>
              <SelectContent alignItemWithTrigger={false}>
                <SelectGroup>
                  {accountOptions.map((account) => (
                    <SelectItem
                      key={account.user_id}
                      value={String(account.user_id)}
                    >
                      {formatAccountLabel(account)}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          )}
        </div>

        {!isEdit && selectedAccount && (
          <div className='bg-muted/30 grid grid-cols-3 gap-2 rounded-lg border p-3 text-xs'>
            <div>
              <p className='text-muted-foreground'>
                {t('Cumulative consumption')}
              </p>
              <p className='mt-0.5 font-medium tabular-nums'>
                {formatMoney(selectedAccount.consumed_quota)}
              </p>
            </div>
            <div>
              <p className='text-muted-foreground'>{t('Settled balance')}</p>
              <p className='mt-0.5 font-medium tabular-nums'>
                {formatMoney(selectedAccount.settled_quota)}
              </p>
            </div>
            <div>
              <p className='text-muted-foreground'>{t('Unsettled')}</p>
              <p className='mt-0.5 font-medium tabular-nums'>
                {formatMoney(selectedAccount.unsettled_quota)}
              </p>
            </div>
          </div>
        )}

        <div className='space-y-1.5'>
          <div className='flex items-center justify-between gap-2'>
            <Label htmlFor='settlement-amount-usd'>
              {t('Settlement amount (USD)')}
            </Label>
            {!isEdit && selectedAccount && selectedAccount.unsettled_quota > 0 && (
              <Button
                type='button'
                variant='link'
                size='sm'
                className='h-auto p-0 text-xs'
                onClick={() => {
                  setAmountInput(
                    formatQuotaAsUSDInput(
                      selectedAccount.unsettled_quota,
                      props.quotaPerUnit
                    )
                  )
                  setExactQuotaOverride(selectedAccount.unsettled_quota)
                  setFieldError('')
                }}
              >
                {t('Fill unsettled amount')}
              </Button>
            )}
          </div>
          <Input
            id='settlement-amount-usd'
            type='number'
            step='any'
            min='0'
            inputMode='decimal'
            placeholder='0.00'
            value={amountInput}
            onChange={(event) => {
              setAmountInput(event.target.value)
              setExactQuotaOverride(null)
              setFieldError('')
            }}
          />
          {hasValidPreview && (
            <p className='text-muted-foreground text-xs tabular-nums'>
              {t('Display amount')}:{' '}
              {formatBillingCurrencyFromUSD(parsedPreviewUSD, {
                locale,
                abbreviate: false,
                digitsLarge: 6,
                digitsSmall: 6,
              })}
            </p>
          )}
        </div>

        <div className='space-y-1.5'>
          <Label>{t('Settlement time')}</Label>
          <DateTimePicker
            value={settledDate}
            onChange={(date) => {
              setSettledDate(date)
              setFieldError('')
            }}
            placeholder={t('Select settlement time')}
          />
          <p className='text-muted-foreground text-xs'>
            {t(
              'Defaults to the current time. You can select a past date and time to backfill earlier settlements.'
            )}
          </p>
        </div>

        <div className='space-y-1.5'>
          <Label htmlFor='settlement-remark'>
            {t('Remark')} ({t('Optional')})
          </Label>
          <Textarea
            id='settlement-remark'
            rows={3}
            maxLength={MAX_REMARK_LENGTH}
            placeholder={t('Add an optional note for this settlement')}
            value={remark}
            onChange={(event) => setRemark(event.target.value)}
          />
        </div>

        {fieldError && (
          <p role='alert' className='text-destructive text-sm'>
            {fieldError}
          </p>
        )}
      </form>
    </Dialog>
  )
}
