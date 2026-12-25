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
import { Loader2, Pencil, Power, RotateCw } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { formatTimestampToDate } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { ROLE } from '@/lib/roles'
import { createServerError } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { repushChannelDispatch, restoreDispatchRemoteChannel } from '../api'
import { channelsQueryKeys } from '../lib'
import {
  dispatchBadgeVariant,
  extractEditableRemoteTargets,
  formatDispatchLabel,
  isEditableRemoteDispatchEntry,
  isRepushable,
  parseDispatchInfo,
  type DispatchEntry,
  type EditableRemoteDispatchTarget,
} from '../lib/dispatch-info'
import { RemoteChannelEditDialog } from './dialogs/remote-channel-edit-dialog'

export function DispatchInfoCell(props: {
  channelId: number
  channelName?: string
  raw?: string | null
}) {
  const { t } = useTranslation()
  const isRoot = useAuthStore(
    (state) => state.auth.user?.role === ROLE.SUPER_ADMIN
  )
  const queryClient = useQueryClient()
  const [target, setTarget] = useState<DispatchEntry | null>(null)
  const [editTarget, setEditTarget] =
    useState<EditableRemoteDispatchTarget | null>(null)
  const [restoringKey, setRestoringKey] = useState<string | null>(null)
  const restoreMutation = useMutation({
    mutationFn: async (entry: EditableRemoteDispatchTarget) => {
      return restoreDispatchRemoteChannel(props.channelId, entry.ds, entry.rid)
    },
    onMutate: (entry) => {
      setRestoringKey(`${entry.ds}:${entry.rid}`)
    },
    onSuccess: (updated) => {
      toast.success(t('Enabled status restored'))
      queryClient.setQueryData(
        [
          'channel-dispatch-remote',
          props.channelId,
          updated.downstream,
          updated.remote_channel_id,
        ],
        updated
      )
      void queryClient.invalidateQueries({
        queryKey: channelsQueryKeys.lists(),
      })
    },
    onError: (error: unknown) =>
      handleServerError(error, t('Failed to restore enabled status')),
    onSettled: () => {
      setRestoringKey(null)
    },
  })
  const mutation = useMutation({
    mutationFn: async (entry: DispatchEntry) => {
      const res = await repushChannelDispatch(
        props.channelId,
        entry.ds ?? '',
        entry.g ?? ''
      )
      if (!res.success) {
        throw createServerError(res, t('Failed to request re-push'))
      }
      return res
    },
    onSuccess: () => {
      toast.success(
        t('Re-push requested, the dispatcher will process it shortly')
      )
      setTarget(null)
      void queryClient.invalidateQueries({
        queryKey: channelsQueryKeys.lists(),
      })
    },
    onError: (error: unknown) =>
      handleServerError(error, t('Failed to request re-push')),
  })
  if (!props.raw) {
    return <span className='text-muted-foreground text-xs'>-</span>
  }
  const entries = parseDispatchInfo(props.raw)
  if (!entries) {
    const legacyStatus = props.raw.trim()
    const canShowLegacy =
      isRoot ||
      ['waiting', 'pending', 'paused', 'ok', 'dead', 'failed'].includes(
        legacyStatus
      )
    return <span className='text-xs'>{canShowLegacy ? props.raw : '-'}</span>
  }

  const editableTargets = isRoot ? extractEditableRemoteTargets(entries) : []

  const openRemoteEdit = (entry: DispatchEntry) => {
    if (!isRoot || !isEditableRemoteDispatchEntry(entry)) return
    setEditTarget({
      ds: entry.ds,
      rid: entry.rid,
      g: entry.g,
      st: entry.st,
      name: entry.name,
      old: entry.old,
    })
  }

  return (
    <>
      <div className='flex flex-wrap gap-1'>
        {entries.map((e) => {
          const st = String(e.st ?? '')
          const key = `${e.ds ?? ''}/${e.g ?? ''}/${e.rid ?? ''}/${st}`
          const canEditRemote = isRoot && isEditableRemoteDispatchEntry(e)
          const hasDetail =
            e.rid != null || e.t != null || (isRoot && (!!e.rsn || !!e.err))
          let badgeClassName: string | undefined
          if (canEditRemote) {
            badgeClassName = 'cursor-pointer hover:underline'
          } else if (hasDetail) {
            badgeClassName = 'cursor-help'
          }
          const badge = (
            <StatusBadge
              label={formatDispatchLabel(e, isRoot)}
              variant={dispatchBadgeVariant(st)}
              size='sm'
              copyable={false}
              className={badgeClassName}
              onClick={
                canEditRemote
                  ? (event) => {
                      event.stopPropagation()
                      openRemoteEdit(e)
                    }
                  : undefined
              }
            />
          )
          return (
            <span
              key={key}
              className='inline-flex max-w-full min-w-0 items-center gap-0.5'
            >
              {hasDetail ? (
                <TooltipProvider>
                  <Tooltip>
                    <TooltipTrigger render={badge} />
                    <TooltipContent side='top'>
                      <div className='max-w-xs space-y-0.5 text-xs break-words'>
                        {e.g && (
                          <div>
                            {t('Group')}: {e.g}
                          </div>
                        )}
                        {e.rid != null && <div>ID: {e.rid}</div>}
                        {e.t != null && (
                          <div>
                            {t('Disabled at')}: {formatTimestampToDate(e.t)}
                          </div>
                        )}
                        {isRoot && e.rsn && (
                          <div>
                            {t('Reason')}: {e.rsn}
                          </div>
                        )}
                        {isRoot && e.err && (
                          <div className='break-all'>
                            {t('Error')}: {e.err}
                          </div>
                        )}
                        {canEditRemote && (
                          <div className='text-muted-foreground pt-0.5'>
                            {t('Click to edit on customer site')}
                          </div>
                        )}
                      </div>
                    </TooltipContent>
                  </Tooltip>
                </TooltipProvider>
              ) : (
                badge
              )}
              {canEditRemote && st === 'dead' && (
                <Button
                  variant='ghost'
                  size='icon-xs'
                  aria-label={t('Restore Enabled Status')}
                  title={t('Restore Enabled Status')}
                  disabled={restoreMutation.isPending}
                  className='text-success hover:text-success shrink-0'
                  onClick={(event) => {
                    event.stopPropagation()
                    if (restoreMutation.isPending) return
                    restoreMutation.mutate({
                      ds: e.ds,
                      rid: e.rid,
                      g: e.g,
                      st: e.st,
                      name: e.name,
                      old: e.old,
                    })
                  }}
                >
                  {restoringKey === `${e.ds}:${e.rid}` ? (
                    <Loader2 className='animate-spin' aria-hidden='true' />
                  ) : (
                    <Power aria-hidden='true' />
                  )}
                </Button>
              )}
              {canEditRemote && (
                <Button
                  variant='ghost'
                  size='icon-xs'
                  aria-label={t('Edit Customer Site Channel')}
                  title={t('Edit Customer Site Channel')}
                  className='shrink-0'
                  onClick={(event) => {
                    event.stopPropagation()
                    openRemoteEdit(e)
                  }}
                >
                  <Pencil aria-hidden='true' />
                </Button>
              )}
              {isRoot && isRepushable(e) && (
                <Button
                  variant='ghost'
                  size='icon-xs'
                  aria-label={t('Re-push')}
                  title={t('Re-push')}
                  className='shrink-0'
                  onClick={() => setTarget(e)}
                >
                  <RotateCw aria-hidden='true' />
                </Button>
              )}
            </span>
          )
        })}
      </div>
      {isRoot && editTarget != null && (
        <RemoteChannelEditDialog
          key={`${props.channelId}:${editTarget.ds}:${editTarget.rid}`}
          open
          onOpenChange={(open) => {
            if (!open) setEditTarget(null)
          }}
          channelId={props.channelId}
          channelName={props.channelName}
          targets={editableTargets}
          initialTarget={editTarget}
        />
      )}
      <ConfirmDialog
        open={isRoot && target != null}
        onOpenChange={(open) => {
          if (!open && !mutation.isPending) setTarget(null)
        }}
        title={t('Confirm Re-push')}
        desc={t(
          'Re-push this channel to {{target}}? Confirmed downstream channels and their usage are kept; a new channel uses the same key. Unfinished requests resume with their existing identity. A disabled channel is re-enabled.',
          { target: target ? `${target.ds}/${target.g ?? ''}` : '' }
        )}
        confirmText={t('Re-push')}
        isLoading={mutation.isPending}
        handleConfirm={() => {
          if (isRoot && target && !mutation.isPending) mutation.mutate(target)
        }}
      />
    </>
  )
}
