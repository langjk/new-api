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

import { SectionPageLayout } from '@/components/layout'
import { Button } from '@/components/ui/button'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import {
  DISPATCHER_CHANNEL_SYNC_LOGS_QUERY_KEY,
  DISPATCHER_SYNC_LOGS_QUERY_KEY,
  triggerDispatcherAction,
} from '@/features/system-settings/operations/dispatcher-api'
import { DispatcherSyncLogsCard } from '@/features/system-settings/operations/dispatcher-sync-logs-card'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { ChannelSyncLogsViewer } from './components/channel-sync-logs-viewer'

type SyncLogsTab = 'channels' | 'runs'

export type SyncLogsProps = {
  initialChannelId?: string
  initialOnlyDelta?: boolean
  onResetSearch?: () => void
}

export function SyncLogs(props: SyncLogsProps = {}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [tab, setTab] = useState<SyncLogsTab>('channels')
  const isRoot = useAuthStore(
    (s) => (s.auth.user?.role ?? 0) >= ROLE.SUPER_ADMIN
  )

  useEffect(() => {
    if (props.initialChannelId) {
      setTab('channels')
    }
  }, [props.initialChannelId])

  const syncNowMutation = useMutation({
    mutationFn: () => triggerDispatcherAction('usage_sync'),
    onSuccess: () => {
      toast.success(t('Dispatcher task completed'))
    },
    onSettled: () => {
      void queryClient.invalidateQueries({
        queryKey: DISPATCHER_CHANNEL_SYNC_LOGS_QUERY_KEY,
      })
      void queryClient.invalidateQueries({
        queryKey: DISPATCHER_SYNC_LOGS_QUERY_KEY,
      })
    },
  })

  // Other admins get only the trimmed log of their own channels: sync runs
  // and manual syncs act on every channel and stay with Root.
  if (!isRoot) {
    return (
      <SectionPageLayout fixedContent>
        <SectionPageLayout.Title>{t('Sync Logs')}</SectionPageLayout.Title>
        <SectionPageLayout.Content>
          <ChannelSyncLogsViewer
            scope='own'
            initialChannelId={props.initialChannelId}
            initialOnlyDelta={props.initialOnlyDelta}
            onResetSearch={props.onResetSearch}
          />
        </SectionPageLayout.Content>
      </SectionPageLayout>
    )
  }

  return (
    <SectionPageLayout fixedContent={tab === 'channels'}>
      <SectionPageLayout.Title>{t('Sync Logs')}</SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <div className='flex flex-wrap items-center gap-2'>
          <Button
            type='button'
            size='sm'
            variant='outline'
            disabled={syncNowMutation.isPending}
            onClick={() => syncNowMutation.mutate()}
          >
            {t('Sync usage now')}
          </Button>
          <Tabs
            value={tab}
            onValueChange={(value) =>
              setTab(value === 'runs' ? 'runs' : 'channels')
            }
          >
            <TabsList aria-label={t('Sync Logs')}>
              <TabsTrigger value='channels'>
                {t('Downstream channels')}
              </TabsTrigger>
              <TabsTrigger value='runs'>{t('Sync runs')}</TabsTrigger>
            </TabsList>
          </Tabs>
        </div>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        {tab === 'channels' ? (
          <ChannelSyncLogsViewer
            initialChannelId={props.initialChannelId}
            initialOnlyDelta={props.initialOnlyDelta}
            onResetSearch={props.onResetSearch}
          />
        ) : (
          <DispatcherSyncLogsCard />
        )}
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
