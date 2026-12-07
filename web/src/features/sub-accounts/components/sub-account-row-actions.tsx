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
import { KeyRound, LogOut, Pencil, Power, PowerOff, Trash2 } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { DataTableRowActionMenu } from '@/components/data-table'
import { Button } from '@/components/ui/button'
import {
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
} from '@/components/ui/dropdown-menu'
import { USER_STATUS } from '@/features/users/constants'

import type { SubAccount, SubAccountManageAction } from '../types'

// Every action but enable ends the sub-account's sessions or removes the
// account, so it is confirmed before security verification starts.
type ConfirmedAction = Exclude<SubAccountManageAction, 'enable'>

const CONFIRM_COPY: Record<
  ConfirmedAction,
  { title: string; desc: string; confirm: string; destructive: boolean }
> = {
  disable: {
    title: 'Disable sub-account',
    desc: 'Disable {{username}}? The sub-account is signed out and cannot sign in until you enable it again. Its channels stay as they are.',
    confirm: 'Disable',
    destructive: true,
  },
  logout: {
    title: 'Sign out sub-account',
    desc: 'Sign {{username}} out of every browser session?',
    confirm: 'Sign out',
    destructive: false,
  },
  reset_password: {
    title: 'Reset sub-account password',
    desc: 'Generate a new password for {{username}}? The current password stops working, every session is signed out, and the new password must be changed at the next sign-in.',
    confirm: 'Reset password',
    destructive: true,
  },
  delete: {
    title: 'Delete sub-account',
    desc: 'Delete {{username}}? The sub-account can no longer sign in, and its channels are transferred to you.',
    confirm: 'Delete',
    destructive: true,
  },
}

type SubAccountRowActionsProps = {
  account: SubAccount
  pending: boolean
  /** True while security verification shows; the confirm dialog yields to it. */
  verificationActive: boolean
  onEdit: (account: SubAccount) => void
  onManage: (
    account: SubAccount,
    action: SubAccountManageAction
  ) => Promise<boolean>
}

export function SubAccountRowActions(props: SubAccountRowActionsProps) {
  const { t } = useTranslation()
  const [confirming, setConfirming] = useState<ConfirmedAction | null>(null)
  const disabled = props.account.status === USER_STATUS.DISABLED
  const copy = confirming ? CONFIRM_COPY[confirming] : null

  const confirm = async () => {
    const action = confirming
    if (!action) return
    await props.onManage(props.account, action)
    setConfirming(null)
  }

  return (
    <div className='flex justify-end gap-1'>
      <Button
        variant='ghost'
        size='icon-sm'
        disabled={props.pending}
        onClick={() => props.onEdit(props.account)}
        aria-label={t('Edit')}
      >
        <Pencil />
      </Button>
      <DataTableRowActionMenu
        ariaLabel={t('Actions for {{name}}', { name: props.account.username })}
        contentClassName='w-48'
      >
        {disabled ? (
          <DropdownMenuItem
            disabled={props.pending}
            onClick={() => void props.onManage(props.account, 'enable')}
          >
            {t('Enable')}
            <DropdownMenuShortcut>
              <Power size={16} />
            </DropdownMenuShortcut>
          </DropdownMenuItem>
        ) : (
          <DropdownMenuItem
            disabled={props.pending}
            onClick={() => setConfirming('disable')}
          >
            {t('Disable')}
            <DropdownMenuShortcut>
              <PowerOff size={16} />
            </DropdownMenuShortcut>
          </DropdownMenuItem>
        )}
        <DropdownMenuItem
          disabled={props.pending}
          onClick={() => setConfirming('logout')}
        >
          {t('Sign out')}
          <DropdownMenuShortcut>
            <LogOut size={16} />
          </DropdownMenuShortcut>
        </DropdownMenuItem>
        <DropdownMenuItem
          disabled={props.pending}
          onClick={() => setConfirming('reset_password')}
        >
          {t('Reset password')}
          <DropdownMenuShortcut>
            <KeyRound size={16} />
          </DropdownMenuShortcut>
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <DropdownMenuItem
          disabled={props.pending}
          onClick={() => setConfirming('delete')}
          className='text-destructive focus:text-destructive'
        >
          {t('Delete')}
          <DropdownMenuShortcut>
            <Trash2 size={16} />
          </DropdownMenuShortcut>
        </DropdownMenuItem>
      </DataTableRowActionMenu>

      {copy ? (
        <ConfirmDialog
          open={!props.verificationActive}
          onOpenChange={(open) => {
            if (!open && !props.pending) setConfirming(null)
          }}
          title={t(copy.title)}
          desc={t(copy.desc, { username: props.account.username })}
          confirmText={t(copy.confirm)}
          destructive={copy.destructive}
          isLoading={props.pending}
          handleConfirm={() => void confirm()}
        />
      ) : null}
    </div>
  )
}
