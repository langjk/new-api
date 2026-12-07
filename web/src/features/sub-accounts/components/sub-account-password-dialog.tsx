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
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

import type { SubAccountCredential } from '../types'

type SubAccountPasswordDialogProps = {
  credential: SubAccountCredential
  onClose: () => void
}

/** Shows a system-generated sub-account password once. */
export function SubAccountPasswordDialog(props: SubAccountPasswordDialogProps) {
  const { t } = useTranslation()
  const siteUrl = typeof window !== 'undefined' ? window.location.origin : ''
  const copyAllText = [
    siteUrl ? `${t('Site URL')}: ${siteUrl}` : '',
    `${t('Username')}: ${props.credential.username}`,
    `${t('Password')}: ${props.credential.password}`,
  ]
    .filter(Boolean)
    .join('\n')

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
      title={t('Sub-account password')}
      description={t(
        'Copy this password now. It will not be shown again. The sub-account must change it at first sign-in.'
      )}
      contentClassName='sm:max-w-md'
      contentHeight='auto'
      footer={
        <>
          <CopyButton
            value={copyAllText}
            variant='outline'
            size='default'
            tooltip={t('Copy site URL, username, and password')}
            aria-label={t('Copy All')}
          >
            {t('Copy All')}
          </CopyButton>
          <Button onClick={props.onClose}>{t('Close')}</Button>
        </>
      }
    >
      <div className='space-y-4 py-2'>
        <div className='space-y-2'>
          <Label htmlFor='sub-account-username'>{t('Username')}</Label>
          <div className='flex gap-2'>
            <Input
              id='sub-account-username'
              value={props.credential.username}
              readOnly
              autoComplete='off'
            />
            <CopyButton
              value={props.credential.username}
              variant='outline'
              tooltip={t('Copy username')}
              aria-label={t('Copy username')}
            />
          </div>
        </div>
        <div className='space-y-2'>
          <Label htmlFor='sub-account-password'>{t('Password')}</Label>
          <div className='flex gap-2'>
            <Input
              id='sub-account-password'
              value={props.credential.password}
              readOnly
              autoComplete='off'
              className='font-mono'
            />
            <CopyButton
              value={props.credential.password}
              variant='outline'
              tooltip={t('Copy password')}
              aria-label={t('Copy password')}
            />
          </div>
        </div>
      </div>
    </Dialog>
  )
}
