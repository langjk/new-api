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
import { Info } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { StatusBadge, type StatusVariant } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import {
  Popover,
  PopoverContent,
  PopoverDescription,
  PopoverHeader,
  PopoverTitle,
  PopoverTrigger,
} from '@/components/ui/popover'

type StatusGuideItem = {
  id: string
  label: string
  description: string
  variant: StatusVariant
  type?: 'badge' | 'text'
}

function StatusGuideList(props: {
  title: string
  items: readonly StatusGuideItem[]
}) {
  return (
    <div className='space-y-1.5'>
      <div className='text-muted-foreground text-xs font-medium'>
        {props.title}
      </div>
      <div className='space-y-1.5'>
        {props.items.map((item) => (
          <div
            key={item.id}
            className='flex items-start justify-between gap-3 text-xs'
          >
            <div className='shrink-0 pt-0.5'>
              <StatusBadge
                variant={item.variant}
                label={item.label}
                type={item.type ?? 'badge'}
                copyable={false}
              />
            </div>
            <p className='text-muted-foreground min-w-0 flex-1 leading-relaxed'>
              {item.description}
            </p>
          </div>
        ))}
      </div>
    </div>
  )
}

export function SyncStatusGuidePopover(props: { mode?: 'channels' | 'runs' }) {
  const { t } = useTranslation()
  const mode = props.mode ?? 'channels'

  const channelEventItems: StatusGuideItem[] = [
    {
      id: 'quota_changed',
      label: t('Usage changed'),
      description: t('Downstream channel usage changed during this sync.'),
      variant: 'info',
    },
    {
      id: 'marked_dead',
      label: t('Marked disabled'),
      description: t('Downstream channel was detected as disabled.'),
      variant: 'danger',
    },
    {
      id: 'ban_recheck',
      label: t('30m ban readback'),
      description: t(
        'Rechecks ban reason and final usage within 30 minutes after disable.'
      ),
      variant: 'cyan',
    },
    {
      id: 'post_ban_monitor',
      label: t('Post-30m status monitor'),
      description: t(
        'Monitors disabled channel status and usage after the 30-minute window.'
      ),
      variant: 'blue',
    },
    {
      id: 'settled',
      label: t('Settled'),
      description: t('Final usage reconciliation completed after disable.'),
      variant: 'purple',
    },
    {
      id: 'finalized',
      label: t('Lifecycle ended'),
      description: t(
        'Disabled channel remained unchanged for 7 days and stopped syncing.'
      ),
      variant: 'neutral',
    },
    {
      id: 'reactivated',
      label: t('Reactivated'),
      description: t(
        'Previously disabled downstream channel is enabled again.'
      ),
      variant: 'success',
    },
    {
      id: 'ban_updated',
      label: t('Ban info updated'),
      description: t('Downstream ban reason or ban time changed.'),
      variant: 'warning',
    },
    {
      id: 'fetch_failed',
      label: t('Fetch failed'),
      description: t(
        'Failed to fetch channel stats or status from the downstream site.'
      ),
      variant: 'danger',
    },
  ]

  const downstreamStatusItems: StatusGuideItem[] = [
    {
      id: 'enabled',
      label: t('Enabled'),
      description: t('Channel is active on the downstream site.'),
      variant: 'success',
      type: 'text',
    },
    {
      id: 'manual_disabled',
      label: t('Manually disabled'),
      description: t('Channel was manually disabled on the downstream site.'),
      variant: 'warning',
      type: 'text',
    },
    {
      id: 'auto_disabled',
      label: t('Auto disabled'),
      description: t(
        'Channel was automatically disabled by the downstream site.'
      ),
      variant: 'danger',
      type: 'text',
    },
  ]

  const runStatusItems: StatusGuideItem[] = [
    {
      id: 'success',
      label: t('Success'),
      description: t('All targeted downstream sync requests succeeded.'),
      variant: 'success',
    },
    {
      id: 'partial',
      label: t('Partial'),
      description: t('Some targets succeeded while others failed in this run.'),
      variant: 'warning',
    },
    {
      id: 'failed',
      label: t('Failed'),
      description: t('The sync run failed before completing successfully.'),
      variant: 'danger',
    },
  ]

  return (
    <Popover>
      <PopoverTrigger
        render={
          <Button type='button' variant='outline' className='gap-1.5'>
            <Info className='size-3.5' aria-hidden='true' />
            {t('Status guide')}
          </Button>
        }
      />
      <PopoverContent
        align='end'
        className='max-h-[75vh] w-[min(460px,calc(100vw-2rem))] overflow-y-auto p-3.5'
      >
        <PopoverHeader>
          <PopoverTitle>{t('Status guide')}</PopoverTitle>
          <PopoverDescription className='text-xs'>
            {mode === 'channels'
              ? t(
                  'Usage changed only is enabled by default. Turn it off to also view status checks and fetch failures without usage delta.'
                )
              : t(
                  'Summary of sync run statuses recorded for scheduled and manual dispatcher syncs.'
                )}
          </PopoverDescription>
        </PopoverHeader>

        {mode === 'channels' ? (
          <div className='space-y-3'>
            <StatusGuideList
              title={t('Sync events')}
              items={channelEventItems}
            />
            <div className='border-border/60 border-t pt-2.5'>
              <StatusGuideList
                title={t('Downstream status')}
                items={downstreamStatusItems}
              />
            </div>
          </div>
        ) : (
          <StatusGuideList title={t('Status')} items={runStatusItems} />
        )}
      </PopoverContent>
    </Popover>
  )
}
