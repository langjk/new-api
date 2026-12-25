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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  AlertTriangle,
  Globe,
  Info,
  Loader2,
  Power,
  PowerOff,
  RefreshCw,
  ShieldAlert,
} from 'lucide-react'
import { useEffect, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge, type StatusVariant } from '@/components/status-badge'
import { Badge } from '@/components/ui/badge'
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
import { IconBadge } from '@/components/ui/icon-badge'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { formatTimestampToDate } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { getServerErrorMessage } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'

import {
  getDispatchRemoteChannel,
  restoreDispatchRemoteChannel,
  updateDispatchRemoteChannel,
  type DispatchRemoteChannelDetail,
} from '../../api'
import { channelsQueryKeys } from '../../lib'
import {
  dispatchBadgeVariant,
  type EditableRemoteDispatchTarget,
} from '../../lib/dispatch-info'
import {
  buildRemoteChannelUpdatePayload,
  remoteChannelBasicSchema,
  toRemoteChannelFormValues,
  type RemoteChannelBasicFormValues,
} from '../../lib/remote-channel-edit'

export type RemoteChannelEditDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  channelId: number
  channelName?: string
  targets: EditableRemoteDispatchTarget[]
  initialTarget: EditableRemoteDispatchTarget | null
}

function getRemoteStatusBadge(
  status: number,
  t: (key: string) => string
): { label: string; variant: StatusVariant } {
  if (status === 1) {
    return { label: t('Enabled'), variant: 'success' }
  }
  if (status === 2) {
    return { label: t('Disabled'), variant: 'danger' }
  }
  if (status === 3) {
    return { label: t('Auto Disabled'), variant: 'warning' }
  }
  return { label: t('Unknown'), variant: 'neutral' }
}

const DEFAULT_FORM_VALUES: RemoteChannelBasicFormValues = {
  name: '',
  status: 1,
  priority: '0',
  weight: '0',
  auto_ban: true,
}

export function RemoteChannelEditDialog(props: RemoteChannelEditDialogProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [selectedKey, setSelectedKey] = useState<string>(() =>
    props.initialTarget
      ? `${props.initialTarget.ds}:${props.initialTarget.rid}`
      : ''
  )
  const [restoredKeys, setRestoredKeys] = useState<string[]>([])

  const activeTarget =
    props.targets.find((item) => `${item.ds}:${item.rid}` === selectedKey) ??
    props.initialTarget ??
    props.targets[0] ??
    null

  const remoteQueryKey = [
    'channel-dispatch-remote',
    props.channelId,
    activeTarget?.ds ?? '',
    activeTarget?.rid ?? 0,
  ] as const

  const detailQuery = useQuery({
    queryKey: remoteQueryKey,
    queryFn: () => {
      if (!activeTarget) {
        return Promise.reject(new Error('Downstream channel target not found'))
      }
      return getDispatchRemoteChannel(
        props.channelId,
        activeTarget.ds,
        activeTarget.rid
      )
    },
    enabled: props.open && activeTarget !== null,
    gcTime: 0,
    retry: false,
    refetchOnWindowFocus: false,
    meta: { errorToast: false },
  })

  const form = useForm<RemoteChannelBasicFormValues>({
    resolver: zodResolver(remoteChannelBasicSchema),
    defaultValues: DEFAULT_FORM_VALUES,
  })

  const loadedDetail = detailQuery.data

  useEffect(() => {
    if (!loadedDetail) return
    form.reset(toRemoteChannelFormValues(loadedDetail))
  }, [loadedDetail, form])

  const updateMutation = useMutation({
    mutationFn: async (values: RemoteChannelBasicFormValues) => {
      if (!activeTarget || !loadedDetail) {
        return null
      }
      const payload = buildRemoteChannelUpdatePayload(loadedDetail, values)
      if (Object.keys(payload).length === 0) {
        return loadedDetail
      }
      return updateDispatchRemoteChannel(
        props.channelId,
        activeTarget.ds,
        activeTarget.rid,
        payload
      )
    },
    onSuccess: (updated: DispatchRemoteChannelDetail | null) => {
      if (!updated) return
      queryClient.setQueryData(remoteQueryKey, updated)
      form.reset(toRemoteChannelFormValues(updated))
      toast.success(t('Customer site channel updated'))
      void queryClient.invalidateQueries({
        queryKey: channelsQueryKeys.lists(),
      })
    },
    onError: (error: unknown) => {
      handleServerError(error, t('Failed to update customer site channel'))
    },
  })

  const restoreMutation = useMutation({
    mutationFn: async () => {
      if (!activeTarget) {
        return null
      }
      return restoreDispatchRemoteChannel(
        props.channelId,
        activeTarget.ds,
        activeTarget.rid
      )
    },
    onSuccess: (updated: DispatchRemoteChannelDetail | null) => {
      if (!updated) return
      const key = `${updated.downstream}:${updated.remote_channel_id}`
      setRestoredKeys((prev) => (prev.includes(key) ? prev : [...prev, key]))
      queryClient.setQueryData(remoteQueryKey, updated)
      form.reset(toRemoteChannelFormValues(updated))
      toast.success(t('Enabled status restored'))
      void queryClient.invalidateQueries({
        queryKey: channelsQueryKeys.lists(),
      })
    },
    onError: (error: unknown) => {
      handleServerError(error, t('Failed to restore enabled status'))
    },
  })

  const isMutating = updateMutation.isPending || restoreMutation.isPending
  const isBusy = detailQuery.isLoading || isMutating
  const isDirty = form.formState.isDirty
  const canSave = Boolean(loadedDetail) && isDirty && !isBusy

  const activeKey = activeTarget ? `${activeTarget.ds}:${activeTarget.rid}` : ''
  const isLocalDead =
    activeTarget?.st === 'dead' && !restoredKeys.includes(activeKey)
  const isRemoteDisabled =
    loadedDetail !== undefined && loadedDetail.status !== 1
  const showRestoreButton =
    Boolean(activeTarget) &&
    !detailQuery.isLoading &&
    !detailQuery.isError &&
    (isLocalDead || isRemoteDisabled)

  const handleSelectTarget = (target: EditableRemoteDispatchTarget) => {
    if (isMutating) return
    const nextKey = `${target.ds}:${target.rid}`
    if (nextKey === `${activeTarget?.ds}:${activeTarget?.rid}`) return
    setSelectedKey(nextKey)
  }

  const handleSubmit = form.handleSubmit((values) => {
    if (!canSave) return
    updateMutation.mutate(values)
  })

  const liveStatusBadge = loadedDetail
    ? getRemoteStatusBadge(loadedDetail.status, t)
    : null
  const displayGroup = loadedDetail?.group || activeTarget?.g || ''
  const isAutoDisabled = loadedDetail?.status === 3

  const description = props.channelName
    ? t(
        'Master channel #{{id}} ({{name}}) — changes apply directly to the customer site, not this hub.',
        { id: props.channelId, name: props.channelName }
      )
    : t(
        'Master channel #{{id}} — changes apply directly to the customer site, not this hub.',
        { id: props.channelId }
      )

  return (
    <Dialog
      open={props.open}
      onOpenChange={(nextOpen) => {
        if (!nextOpen && isMutating) return
        props.onOpenChange(nextOpen)
      }}
      contentClassName='sm:max-w-xl'
      title={
        <span className='flex items-center gap-2.5'>
          <IconBadge tone='info' size='md'>
            <Globe aria-hidden='true' />
          </IconBadge>
          <span>{t('Edit Customer Site Channel')}</span>
        </span>
      }
      description={description}
      footer={
        <div className='flex w-full flex-wrap items-center justify-between gap-2'>
          <div className='text-muted-foreground hidden items-center gap-1.5 text-xs sm:flex'>
            {activeTarget && (
              <span>
                {t('Target customer site')}:{' '}
                <span className='text-foreground font-medium'>
                  {activeTarget.ds}
                </span>{' '}
                <span className='font-mono'>#{activeTarget.rid}</span>
              </span>
            )}
          </div>
          <div className='ml-auto flex items-center gap-2'>
            <Button
              type='button'
              variant='outline'
              disabled={isMutating}
              onClick={() => props.onOpenChange(false)}
            >
              {t('Cancel')}
            </Button>
            <Button
              type='submit'
              form='remote-channel-edit-form'
              disabled={!canSave}
            >
              {updateMutation.isPending && (
                <Loader2
                  className='mr-1.5 size-4 animate-spin'
                  aria-hidden='true'
                />
              )}
              {updateMutation.isPending
                ? t('Saving...')
                : t('Save to Customer Site')}
            </Button>
          </div>
        </div>
      }
    >
      <div className='space-y-4'>
        {props.targets.length > 1 && (
          <div className='space-y-1.5'>
            <div className='text-muted-foreground text-xs font-medium'>
              {t('Switch customer site target')} ({props.targets.length})
            </div>
            <div
              role='tablist'
              aria-label={t('Customer site targets')}
              className='flex flex-wrap gap-1.5'
            >
              {props.targets.map((target) => {
                const key = `${target.ds}:${target.rid}`
                const isActive =
                  activeTarget !== null &&
                  activeTarget.ds === target.ds &&
                  activeTarget.rid === target.rid
                const badgeVariant = dispatchBadgeVariant(
                  String(target.st ?? '')
                )
                return (
                  <Button
                    key={key}
                    type='button'
                    role='tab'
                    aria-selected={isActive}
                    size='sm'
                    variant={isActive ? 'secondary' : 'outline'}
                    disabled={isMutating}
                    className={cn(
                      'h-auto gap-1.5 px-2.5 py-1.5 text-xs',
                      isActive && 'border-primary/40 ring-primary/20 ring-1'
                    )}
                    onClick={() => handleSelectTarget(target)}
                  >
                    <span
                      className={cn(
                        'inline-block size-1.5 shrink-0 rounded-full',
                        badgeVariant === 'success' && 'bg-success',
                        badgeVariant === 'danger' && 'bg-destructive',
                        badgeVariant === 'neutral' && 'bg-muted-foreground/60'
                      )}
                      aria-hidden='true'
                    />
                    <span className='font-medium'>{target.ds}</span>
                    <span className='text-muted-foreground font-mono'>
                      #{target.rid}
                    </span>
                    {target.g && (
                      <span className='text-muted-foreground max-w-24 truncate'>
                        ({target.g})
                      </span>
                    )}
                    {target.old === 1 && (
                      <Badge
                        variant='outline'
                        className='h-4 px-1 text-[10px] font-normal'
                      >
                        {t('Historical')}
                      </Badge>
                    )}
                  </Button>
                )
              })}
            </div>
          </div>
        )}

        {activeTarget && (
          <div className='bg-muted/40 space-y-2 rounded-lg border px-3.5 py-3'>
            <div className='flex flex-wrap items-center justify-between gap-2'>
              <div className='flex flex-wrap items-center gap-2 text-xs'>
                <Badge variant='secondary' className='font-medium'>
                  {activeTarget.ds}
                </Badge>
                <span className='text-foreground font-mono font-medium'>
                  #{activeTarget.rid}
                </span>
                {displayGroup && (
                  <span className='text-muted-foreground'>
                    {t('Group')}:{' '}
                    <span className='text-foreground'>{displayGroup}</span>
                  </span>
                )}
                {liveStatusBadge && (
                  <StatusBadge
                    label={liveStatusBadge.label}
                    variant={liveStatusBadge.variant}
                    size='sm'
                    copyable={false}
                  />
                )}
              </div>
              <div className='flex items-center gap-1.5'>
                {showRestoreButton && (
                  <Button
                    type='button'
                    variant='outline'
                    size='sm'
                    disabled={detailQuery.isFetching || isMutating}
                    className='border-success/50 bg-success/10 text-success hover:bg-success/15 h-7 gap-1.5 px-2.5 text-xs'
                    onClick={() => restoreMutation.mutate()}
                  >
                    {restoreMutation.isPending ? (
                      <Loader2
                        className='size-3.5 animate-spin'
                        aria-hidden='true'
                      />
                    ) : (
                      <Power className='size-3.5' aria-hidden='true' />
                    )}
                    <span>
                      {restoreMutation.isPending
                        ? t('Restoring...')
                        : t('Restore Enabled Status')}
                    </span>
                  </Button>
                )}
                <Button
                  type='button'
                  variant='ghost'
                  size='icon-xs'
                  aria-label={t('Refresh')}
                  title={t('Refresh')}
                  disabled={detailQuery.isFetching || isMutating}
                  onClick={() => void detailQuery.refetch()}
                >
                  <RefreshCw
                    className={cn(
                      'size-3.5',
                      detailQuery.isFetching && 'animate-spin'
                    )}
                    aria-hidden='true'
                  />
                </Button>
              </div>
            </div>

            {isLocalDead && loadedDetail?.status === 1 && (
              <div className='border-info/30 bg-info/5 text-foreground flex items-start gap-2 rounded-md border px-2.5 py-2 text-xs'>
                <Info
                  className='text-info mt-0.5 size-3.5 shrink-0'
                  aria-hidden='true'
                />
                <span>
                  {t(
                    'Customer site is already enabled while local cache is disabled. Restore to sync status and usage.'
                  )}
                </span>
              </div>
            )}

            {loadedDetail &&
              loadedDetail.status !== 1 &&
              (loadedDetail.ban_reason || loadedDetail.ban_time) && (
                <div className='border-destructive/25 bg-destructive/5 text-destructive flex items-start gap-2 rounded-md border px-2.5 py-2 text-xs'>
                  <AlertTriangle
                    className='mt-0.5 size-3.5 shrink-0'
                    aria-hidden='true'
                  />
                  <div className='min-w-0 space-y-0.5 break-words'>
                    {loadedDetail.ban_reason && (
                      <div>
                        {t('Reason')}: {loadedDetail.ban_reason}
                      </div>
                    )}
                    {loadedDetail.ban_time && (
                      <div className='text-muted-foreground'>
                        {t('Disabled at')}:{' '}
                        {formatTimestampToDate(loadedDetail.ban_time)}
                      </div>
                    )}
                  </div>
                </div>
              )}

            {loadedDetail?.activation_pending && (
              <div className='text-muted-foreground flex items-center gap-1.5 text-xs'>
                <Info className='size-3.5 shrink-0' aria-hidden='true' />
                <span>
                  {t(
                    'Security gateway activation is pending on the customer site.'
                  )}
                </span>
              </div>
            )}
          </div>
        )}

        {detailQuery.isLoading && (
          <LoadingState
            className='min-h-40'
            message={t('Loading customer site channel...')}
          />
        )}

        {detailQuery.isError && !detailQuery.isLoading && (
          <ErrorState
            className='min-h-40'
            title={t('Failed to load customer site channel')}
            description={getServerErrorMessage(detailQuery.error)}
            onRetry={() => void detailQuery.refetch()}
          />
        )}

        {loadedDetail && !detailQuery.isLoading && !detailQuery.isError && (
          <Form {...form}>
            <form
              id='remote-channel-edit-form'
              onSubmit={handleSubmit}
              className='space-y-4'
            >
              <section className='space-y-4 rounded-lg border p-4'>
                <h4 className='text-muted-foreground text-xs font-medium tracking-wide uppercase'>
                  {t('Basic Info & Status')}
                </h4>

                <FormField
                  control={form.control}
                  name='name'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Channel Name')}</FormLabel>
                      <FormControl>
                        <Input
                          {...field}
                          maxLength={191}
                          disabled={isMutating}
                          placeholder={t('Enter channel name on customer site')}
                        />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                <FormField
                  control={form.control}
                  name='status'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Status')}</FormLabel>
                      <FormControl>
                        <div
                          role='radiogroup'
                          aria-label={t('Status')}
                          className={cn(
                            'grid gap-2',
                            isAutoDisabled ? 'grid-cols-3' : 'grid-cols-2'
                          )}
                        >
                          <Button
                            type='button'
                            role='radio'
                            aria-checked={field.value === 1}
                            variant={
                              field.value === 1 ? 'secondary' : 'outline'
                            }
                            disabled={isMutating}
                            className={cn(
                              'h-9 justify-center gap-1.5 text-xs',
                              field.value === 1 &&
                                'border-success/50 bg-success/10 text-success hover:bg-success/15'
                            )}
                            onClick={() => field.onChange(1)}
                          >
                            <Power className='size-3.5' aria-hidden='true' />
                            <span>{t('Enabled')}</span>
                          </Button>
                          <Button
                            type='button'
                            role='radio'
                            aria-checked={field.value === 2}
                            variant={
                              field.value === 2 ? 'secondary' : 'outline'
                            }
                            disabled={isMutating}
                            className={cn(
                              'h-9 justify-center gap-1.5 text-xs',
                              field.value === 2 &&
                                'border-destructive/40 bg-destructive/10 text-destructive hover:bg-destructive/15'
                            )}
                            onClick={() => field.onChange(2)}
                          >
                            <PowerOff className='size-3.5' aria-hidden='true' />
                            <span>{t('Disabled')}</span>
                          </Button>
                          {isAutoDisabled && (
                            <Button
                              type='button'
                              role='radio'
                              aria-checked={field.value === 3}
                              variant={
                                field.value === 3 ? 'secondary' : 'outline'
                              }
                              disabled={isMutating}
                              className={cn(
                                'h-9 justify-center gap-1.5 text-xs',
                                field.value === 3 &&
                                  'border-warning/50 bg-warning/10 text-warning hover:bg-warning/15'
                              )}
                              onClick={() => field.onChange(3)}
                            >
                              <ShieldAlert
                                className='size-3.5'
                                aria-hidden='true'
                              />
                              <span>{t('Keep Auto-Disabled')}</span>
                            </Button>
                          )}
                        </div>
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </section>

              <section className='space-y-4 rounded-lg border p-4'>
                <h4 className='text-muted-foreground text-xs font-medium tracking-wide uppercase'>
                  {t('Scheduling & Protection')}
                </h4>

                <div className='grid grid-cols-1 gap-4 sm:grid-cols-2'>
                  <FormField
                    control={form.control}
                    name='priority'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Priority')}</FormLabel>
                        <FormControl>
                          <Input
                            {...field}
                            inputMode='numeric'
                            disabled={isMutating}
                            placeholder='0'
                          />
                        </FormControl>
                        <FormDescription className='text-xs'>
                          {t('Higher values are selected first')}
                        </FormDescription>
                        <FormMessage />
                      </FormItem>
                    )}
                  />

                  <FormField
                    control={form.control}
                    name='weight'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Weight')}</FormLabel>
                        <FormControl>
                          <Input
                            {...field}
                            inputMode='numeric'
                            disabled={isMutating}
                            placeholder='0'
                          />
                        </FormControl>
                        <FormDescription className='text-xs'>
                          {t('Relative load-balancing weight')}
                        </FormDescription>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                </div>

                <FormField
                  control={form.control}
                  name='auto_ban'
                  render={({ field }) => (
                    <FormItem className='bg-muted/20 flex flex-row items-center justify-between gap-4 rounded-md border px-3.5 py-2.5'>
                      <div className='space-y-0.5'>
                        <FormLabel className='text-sm'>
                          {t('Auto Disable')}
                        </FormLabel>
                        <FormDescription className='text-xs'>
                          {t(
                            'Automatically disable this channel on the customer site on fatal errors'
                          )}
                        </FormDescription>
                      </div>
                      <FormControl>
                        <Switch
                          checked={field.value}
                          disabled={isMutating}
                          onCheckedChange={field.onChange}
                        />
                      </FormControl>
                    </FormItem>
                  )}
                />
              </section>
            </form>
          </Form>
        )}
      </div>
    </Dialog>
  )
}
