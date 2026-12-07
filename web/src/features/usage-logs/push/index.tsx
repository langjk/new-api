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
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { SectionPageLayout } from '@/components/layout'
import { Button } from '@/components/ui/button'
import {
  DISPATCHER_PUSH_LOGS_QUERY_KEY,
  triggerDispatcherAction,
} from '@/features/system-settings/operations/dispatcher-api'

import { PushLogsViewer } from './components/push-logs-viewer'

export function PushLogs() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()

  const dispatchNowMutation = useMutation({
    mutationFn: () => triggerDispatcherAction('tick'),
    onSuccess: () => {
      toast.success(t('Dispatcher task completed'))
    },
    onSettled: () => {
      void queryClient.invalidateQueries({
        queryKey: DISPATCHER_PUSH_LOGS_QUERY_KEY,
      })
    },
  })

  return (
    <SectionPageLayout fixedContent>
      <SectionPageLayout.Title>{t('Push Logs')}</SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <Button
          type='button'
          size='sm'
          variant='outline'
          disabled={dispatchNowMutation.isPending}
          onClick={() => dispatchNowMutation.mutate()}
        >
          {t('Run dispatch now')}
        </Button>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <PushLogsViewer />
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
