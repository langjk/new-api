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
import { zodResolver } from '@hookform/resolvers/zod'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'

import {
  EMPTY_SUB_ACCOUNT_FORM,
  subAccountFormSchema,
  type SubAccountFormValues,
} from '../lib/sub-account-form'
import type { SubAccount } from '../types'

const FORM_ID = 'sub-account-form'

type SubAccountFormDialogProps = {
  /** The sub-account to edit; without it the dialog creates one. */
  account?: SubAccount
  // Hides the dialog while security verification shows, keeping the form.
  hidden: boolean
  pending: boolean
  onClose: () => void
  onSubmit: (values: SubAccountFormValues) => Promise<boolean>
}

export function SubAccountFormDialog(props: SubAccountFormDialogProps) {
  const { t } = useTranslation()
  const editing = props.account !== undefined
  const form = useForm<SubAccountFormValues>({
    resolver: zodResolver(subAccountFormSchema),
    defaultValues: props.account
      ? {
          username: props.account.username,
          display_name: props.account.display_name,
          remark: props.account.remark,
        }
      : EMPTY_SUB_ACCOUNT_FORM,
  })

  const close = () => {
    if (!props.pending) props.onClose()
  }
  const submit = async (values: SubAccountFormValues) => {
    if (await props.onSubmit(values)) props.onClose()
  }

  return (
    <Dialog
      open={!props.hidden}
      onOpenChange={(open) => {
        if (!open) close()
      }}
      title={editing ? t('Edit sub-account') : t('Create sub-account')}
      description={
        editing
          ? undefined
          : t(
              'The system generates the initial password. The sub-account must change it at first sign-in.'
            )
      }
      contentClassName='sm:max-w-lg'
      contentHeight='auto'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            disabled={props.pending}
            onClick={close}
          >
            {t('Cancel')}
          </Button>
          <Button type='submit' form={FORM_ID} disabled={props.pending}>
            {editing ? t('Save') : t('Create')}
          </Button>
        </>
      }
    >
      <Form {...form}>
        <form
          id={FORM_ID}
          className='space-y-4 py-2'
          onSubmit={form.handleSubmit(submit)}
        >
          <FormField
            control={form.control}
            name='username'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Username')}</FormLabel>
                <FormControl>
                  <Input {...field} autoComplete='off' disabled={editing} />
                </FormControl>
                {editing ? null : (
                  <FormDescription>
                    {t('The username cannot be changed later.')}
                  </FormDescription>
                )}
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='display_name'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Display name')}</FormLabel>
                <FormControl>
                  <Input {...field} autoComplete='off' />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='remark'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Remark')}</FormLabel>
                <FormControl>
                  <Textarea {...field} rows={3} />
                </FormControl>
                <FormDescription>
                  {t('Only you can see this remark.')}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />
        </form>
      </Form>
    </Dialog>
  )
}
