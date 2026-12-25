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
import { KeyRound, ShieldAlert } from 'lucide-react'
import { useId, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import type { AccessTokenItem } from '@/features/security/api'
import { formatTimestamp } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { AuthOperationError } from '@/lib/secure-verification'
import { requireServerSuccess } from '@/lib/server-error-message'

import {
  allowUserAccessTokens,
  getUserAccessTokens,
  revokeUserAccessTokens,
} from '../../api'
import type { User } from '../../types'
import { useUsers } from '../users-provider'

const MAX_REASON_LENGTH = 200

type UserAccessTokensDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  user: Pick<User, 'id' | 'username'>
}

function TokenRow(props: { token: AccessTokenItem }) {
  const { t } = useTranslation()
  const token = props.token
  let status = <Badge variant='secondary'>{t('Active')}</Badge>
  if (token.revoked_at > 0) {
    status = <Badge variant='destructive'>{t('Revoked by risk control')}</Badge>
  } else if (token.expires_at > 0 && token.expires_at * 1000 <= Date.now()) {
    status = <Badge variant='outline'>{t('Expired')}</Badge>
  }
  let lastUsed = t('Never used')
  if (token.last_used_at) {
    lastUsed = t('Last used {{time}}', {
      time: formatTimestamp(token.last_used_at),
    })
    if (token.last_used_ip) lastUsed += ` · ${token.last_used_ip}`
  }
  return (
    <li className='space-y-1 py-3'>
      <div className='flex flex-wrap items-center gap-2'>
        <span className='font-medium break-all'>{token.name}</span>
        <code className='text-muted-foreground text-xs'>
          nap_…{token.token_hint}
        </code>
        {status}
      </div>
      <p className='text-muted-foreground flex flex-wrap gap-x-3 gap-y-1 text-xs'>
        <span>
          {t('Created {{time}}', { time: formatTimestamp(token.created_at) })}
        </span>
        <span className='break-all'>{lastUsed}</span>
      </p>
      <p className='text-muted-foreground text-xs break-words'>
        {token.scopes.join(', ')}
      </p>
      {token.revoked_at > 0 && (
        <p className='text-destructive text-xs break-words'>
          {t('Reason: {{reason}}', { reason: token.revoke_reason })}
        </p>
      )}
    </li>
  )
}

export function UserAccessTokensDialog(props: UserAccessTokensDialogProps) {
  const { t } = useTranslation()
  const { requestVerification, verificationActive } = useUsers()
  const reasonId = useId()
  const [reason, setReason] = useState('')
  const [pending, setPending] = useState(false)
  const userId = props.user.id
  const tokens = useQuery({
    queryKey: ['users', 'access-tokens', userId],
    queryFn: () => getUserAccessTokens(userId),
    enabled: props.open,
    retry: false,
  })
  const restriction = tokens.data?.restriction ?? null
  const ownRestriction = restriction !== null && !tokens.data?.inherited

  const close = (open: boolean) => {
    if (pending) return
    if (!open) setReason('')
    props.onOpenChange(open)
  }

  const run = async (
    action: 'revoke_access_tokens' | 'allow_access_tokens'
  ) => {
    const revoking = action === 'revoke_access_tokens'
    setPending(true)
    try {
      const proof = await requestVerification({
        scope: 'admin.user.manage',
        context: { user_id: userId, action },
        title: revoking
          ? t('Verify to revoke access tokens')
          : t('Verify to allow access tokens'),
        description: t(
          'Confirm your identity before changing the account {{username}}.',
          { username: props.user.username }
        ),
      })
      if (!proof) return
      const result = revoking
        ? await revokeUserAccessTokens(userId, reason.trim(), proof.proof_token)
        : await allowUserAccessTokens(userId, proof.proof_token)
      requireServerSuccess(result)
      toast.success(
        revoking
          ? t('Access tokens revoked')
          : t('The user can create access tokens again')
      )
      setReason('')
      await tokens.refetch()
    } catch (error) {
      handleServerError(
        AuthOperationError.from(error),
        t('Failed to update access tokens')
      )
    } finally {
      setPending(false)
    }
  }

  let content: ReactNode
  if (tokens.isPending) {
    content = <LoadingState size='sm' className='min-h-24' />
  } else if (tokens.isError) {
    content = (
      <ErrorState
        className='min-h-40'
        title={t('Failed to load access tokens')}
        onRetry={() => void tokens.refetch()}
      />
    )
  } else {
    content = (
      <div className='space-y-4'>
        {restriction && (
          <Alert variant='destructive'>
            <ShieldAlert aria-hidden='true' />
            <AlertTitle>
              {tokens.data.inherited
                ? t('Restricted through the parent account')
                : t('Access tokens restricted by risk control')}
            </AlertTitle>
            <AlertDescription className='break-words'>
              {t('Reason: {{reason}}', { reason: restriction.reason })}
            </AlertDescription>
          </Alert>
        )}
        {tokens.data.items.length === 0 ? (
          <EmptyState
            icon={KeyRound}
            className='min-h-24'
            title={t('No access tokens')}
          />
        ) : (
          <ul className='divide-y'>
            {tokens.data.items.map((token) => (
              <TokenRow key={token.id} token={token} />
            ))}
          </ul>
        )}
        {!ownRestriction && (
          <div className='space-y-2'>
            <Label htmlFor={reasonId}>{t('Revocation reason')}</Label>
            <Textarea
              id={reasonId}
              value={reason}
              maxLength={MAX_REASON_LENGTH}
              disabled={pending}
              placeholder={t('Shown to the user')}
              onChange={(event) => setReason(event.target.value)}
            />
            <p className='text-muted-foreground text-xs'>
              {t(
                'All access tokens stop working immediately, and the user cannot create new ones until you allow it.'
              )}
            </p>
          </div>
        )}
      </div>
    )
  }

  return (
    <Dialog
      open={props.open && !verificationActive}
      onOpenChange={close}
      title={t('Access tokens of {{username}}', {
        username: props.user.username,
      })}
      footer={
        ownRestriction ? (
          <Button
            disabled={pending}
            onClick={() => void run('allow_access_tokens')}
          >
            {t('Allow new access tokens')}
          </Button>
        ) : (
          <Button
            variant='destructive'
            disabled={pending || !tokens.data || reason.trim() === ''}
            onClick={() => void run('revoke_access_tokens')}
          >
            {t('Revoke all access tokens')}
          </Button>
        )
      }
    >
      {content}
    </Dialog>
  )
}
