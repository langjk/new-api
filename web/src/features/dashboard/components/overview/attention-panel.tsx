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
import { Link } from '@tanstack/react-router'
import { AlertTriangle, ArrowUpRight, CheckCircle2, Clock3 } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StatusBadge, type StatusVariant } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { IconBadge } from '@/components/ui/icon-badge'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import type {
  HubOverviewAuditItem,
  HubOverviewChannelAlert,
  HubOverviewIncidents,
  HubOverviewPushItem,
  HubOverviewSyncItem,
} from '@/features/dashboard/api'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { PanelWrapper } from '../ui/panel-wrapper'
import { formatOverviewTimestamp } from './format'

interface AttentionPanelProps {
  isSuperAdmin: boolean
  loading: boolean
  stagingCount: number
  channelAlerts: HubOverviewChannelAlert[]
  incidents?: HubOverviewIncidents
}

function getSeverityVariant(severity: string): StatusVariant {
  if (severity === 'critical') return 'danger'
  if (severity === 'high') return 'warning'
  return 'neutral'
}

function getDispatchIssueVariant(status: string): StatusVariant {
  if (status === 'failed') return 'danger'
  if (status === 'partial' || status === 'retry') return 'warning'
  return 'neutral'
}

function AllClearState(props: { message: string }) {
  return (
    <div className='text-muted-foreground flex flex-col items-center justify-center gap-2 py-8 text-center text-sm'>
      <CheckCircle2 className='text-success size-6' aria-hidden='true' />
      <span>{props.message}</span>
    </div>
  )
}

function ChannelAlertsList(props: {
  alerts: HubOverviewChannelAlert[]
  isSuperAdmin: boolean
  locale: string | undefined
}) {
  const { t } = useTranslation()

  if (props.alerts.length === 0) {
    return <AllClearState message={t('No auto-disabled channels')} />
  }

  return (
    <div className='divide-border/60 divide-y rounded-xl border'>
      {props.alerts.map((item) => (
        <div
          key={item.id}
          className='flex items-center justify-between gap-3 px-3 py-2.5'
        >
          <div className='min-w-0 flex-1'>
            <div className='flex items-center gap-2'>
              <span className='text-muted-foreground font-mono text-xs tabular-nums'>
                #{item.id}
              </span>
              <span className='truncate text-sm font-medium'>{item.name}</span>
              <StatusBadge
                label={t('Auto-disabled')}
                variant='danger'
                copyable={false}
              />
            </div>
            <div className='text-muted-foreground mt-0.5 flex flex-wrap items-center gap-2 text-xs'>
              <span className='truncate'>{item.group || 'default'}</span>
              {item.creator_username && (
                <>
                  <span>·</span>
                  <span>
                    {item.creator_parent_username
                      ? `${item.creator_parent_username} / ${item.creator_username}`
                      : item.creator_username}
                  </span>
                </>
              )}
              <span>·</span>
              <span className='tabular-nums'>
                {formatOverviewTimestamp(
                  item.test_time || item.created_time,
                  props.locale
                )}
              </span>
            </div>
          </div>
          <Button
            variant='ghost'
            size='sm'
            className='h-7 shrink-0 px-2 text-xs'
            render={<Link to='/channels' />}
          >
            {t('Inspect')}
          </Button>
        </div>
      ))}
    </div>
  )
}

function AuditAlertsList(props: {
  items: HubOverviewAuditItem[]
  locale: string | undefined
}) {
  const { t } = useTranslation()

  if (props.items.length === 0) {
    return (
      <AllClearState
        message={t('No high-risk audit alerts in the last 24 hours')}
      />
    )
  }

  return (
    <div className='divide-border/60 divide-y rounded-xl border'>
      {props.items.map((item) => (
        <div
          key={item.event_id}
          className='flex items-center justify-between gap-3 px-3 py-2.5'
        >
          <div className='min-w-0 flex-1'>
            <div className='flex items-center gap-2'>
              <StatusBadge
                label={item.severity.toUpperCase()}
                variant={getSeverityVariant(item.severity)}
                showDot
                copyable={false}
              />
              <span className='truncate font-mono text-xs font-medium'>
                {item.action}
              </span>
            </div>
            <div className='text-muted-foreground mt-0.5 flex flex-wrap items-center gap-2 text-xs'>
              <span>
                {item.parent_username && item.username
                  ? `${item.parent_username} / ${item.username}`
                  : item.username || t('System')}
              </span>
              {item.route && (
                <>
                  <span>·</span>
                  <span className='truncate font-mono'>{item.route}</span>
                </>
              )}
            </div>
          </div>
          <span className='text-muted-foreground shrink-0 font-mono text-xs tabular-nums'>
            {formatOverviewTimestamp(item.created_at, props.locale)}
          </span>
        </div>
      ))}
    </div>
  )
}

function DispatchIssuesList(props: {
  pushFailures: HubOverviewPushItem[]
  syncIssues: HubOverviewSyncItem[]
  locale: string | undefined
}) {
  const { t } = useTranslation()
  const empty = props.pushFailures.length === 0 && props.syncIssues.length === 0

  if (empty) {
    return (
      <AllClearState
        message={t('No push or sync issues in the last 24 hours')}
      />
    )
  }

  return (
    <div className='divide-border/60 divide-y rounded-xl border'>
      {props.pushFailures.map((item) => (
        <div key={`push-${item.id}`} className='px-3 py-2.5'>
          <div className='flex items-center justify-between gap-2'>
            <div className='flex min-w-0 items-center gap-2'>
              <StatusBadge
                label={t('Push')}
                variant={getDispatchIssueVariant(item.status)}
                copyable={false}
              />
              <span className='truncate text-xs font-medium'>
                #{item.channel_id} {item.channel_name} → {item.downstream}
              </span>
            </div>
            <span className='text-muted-foreground shrink-0 font-mono text-xs tabular-nums'>
              {formatOverviewTimestamp(item.pushed_at, props.locale)}
            </span>
          </div>
          {item.error_message && (
            <p className='text-destructive mt-1 line-clamp-1 text-xs'>
              {item.error_message}
            </p>
          )}
        </div>
      ))}
      {props.syncIssues.map((item) => (
        <div key={`sync-${item.id}`} className='px-3 py-2.5'>
          <div className='flex items-center justify-between gap-2'>
            <div className='flex min-w-0 items-center gap-2'>
              <StatusBadge
                label={t('Sync')}
                variant={getDispatchIssueVariant(item.status)}
                copyable={false}
              />
              <span className='truncate font-mono text-xs font-medium'>
                {item.sync_type}
              </span>
            </div>
            <span className='text-muted-foreground shrink-0 font-mono text-xs tabular-nums'>
              {formatOverviewTimestamp(item.started_at, props.locale)}
            </span>
          </div>
          {(item.error_message || item.summary) && (
            <p className='text-muted-foreground mt-1 line-clamp-1 text-xs'>
              {item.error_message || item.summary}
            </p>
          )}
        </div>
      ))}
    </div>
  )
}

export function AttentionPanel(props: AttentionPanelProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [activeTab, setActiveTab] = useState<'channels' | 'audit' | 'dispatch'>(
    'channels'
  )

  const auditCount =
    (props.incidents?.audit_critical_24h ?? 0) +
    (props.incidents?.audit_high_24h ?? 0)
  const dispatchIssueCount =
    (props.incidents?.push_failed_24h ?? 0) +
    (props.incidents?.sync_failed_24h ?? 0) +
    (props.incidents?.sync_partial_24h ?? 0)

  const hasAlerts =
    props.channelAlerts.length > 0 ||
    (props.isSuperAdmin && (auditCount > 0 || dispatchIssueCount > 0))

  if (!props.isSuperAdmin) {
    return (
      <PanelWrapper
        title={
          <span className='flex items-center gap-2'>
            <IconBadge tone={hasAlerts ? 'warning' : 'success'} size='sm'>
              {hasAlerts ? <AlertTriangle /> : <CheckCircle2 />}
            </IconBadge>
            <span>{t('Channel alerts & status')}</span>
          </span>
        }
        description={t(
          'Auto-disabled channels and staging items requiring attention'
        )}
        loading={props.loading}
        height='h-56'
        headerActions={
          <Button
            variant='ghost'
            size='sm'
            className='h-7 gap-1 px-2 text-xs'
            render={<Link to='/channels' />}
          >
            <span>{t('Channels')}</span>
            <ArrowUpRight className='size-3.5' aria-hidden='true' />
          </Button>
        }
      >
        <div className='space-y-3'>
          {props.stagingCount > 0 && (
            <div className='bg-muted/50 flex items-center justify-between gap-3 rounded-xl border px-3 py-2.5 text-xs'>
              <div className='flex min-w-0 items-center gap-2'>
                <Clock3
                  className='text-warning size-4 shrink-0'
                  aria-hidden='true'
                />
                <span>
                  {t(
                    '{{count}} channel(s) are in the default staging group awaiting group assignment.',
                    { count: formatNumber(props.stagingCount, locale) }
                  )}
                </span>
              </div>
              <Button
                variant='outline'
                size='sm'
                className='h-7 shrink-0 text-xs'
                render={<Link to='/channels' />}
              >
                {t('View')}
              </Button>
            </div>
          )}

          <ChannelAlertsList
            alerts={props.channelAlerts}
            isSuperAdmin={false}
            locale={locale}
          />
        </div>
      </PanelWrapper>
    )
  }

  let footerAction: {
    to: '/channels' | '/usage-logs/audit' | '/usage-logs/push'
    label: string
  } = { to: '/channels', label: t('Open Channels') }
  if (activeTab === 'audit') {
    footerAction = { to: '/usage-logs/audit', label: t('Open Audit Logs') }
  } else if (activeTab === 'dispatch') {
    footerAction = { to: '/usage-logs/push', label: t('Open Push Logs') }
  }

  return (
    <PanelWrapper
      title={
        <span className='flex items-center gap-2'>
          <IconBadge tone={hasAlerts ? 'warning' : 'success'} size='sm'>
            {hasAlerts ? <AlertTriangle /> : <CheckCircle2 />}
          </IconBadge>
          <span>{t('Needs attention')}</span>
        </span>
      }
      description={t(
        'Recent anomalies across channels, security, and dispatch'
      )}
      loading={props.loading}
      height='h-64'
      headerActions={
        <Button
          variant='ghost'
          size='sm'
          className='h-7 gap-1 px-2 text-xs'
          render={<Link to={footerAction.to} />}
        >
          <span>{footerAction.label}</span>
          <ArrowUpRight className='size-3.5' aria-hidden='true' />
        </Button>
      }
    >
      <Tabs
        value={activeTab}
        onValueChange={(value) =>
          setActiveTab(value as 'channels' | 'audit' | 'dispatch')
        }
      >
        <TabsList className='mb-3 w-full justify-start'>
          <TabsTrigger value='channels' className='gap-1.5 text-xs'>
            <span>{t('Channels')}</span>
            <span className='text-muted-foreground font-mono text-[11px] tabular-nums'>
              {formatNumber(props.channelAlerts.length, locale)}
            </span>
          </TabsTrigger>
          <TabsTrigger value='audit' className='gap-1.5 text-xs'>
            <span>{t('Security')}</span>
            <span className='text-muted-foreground font-mono text-[11px] tabular-nums'>
              {formatNumber(auditCount, locale)}
            </span>
          </TabsTrigger>
          <TabsTrigger value='dispatch' className='gap-1.5 text-xs'>
            <span>{t('Dispatch')}</span>
            <span className='text-muted-foreground font-mono text-[11px] tabular-nums'>
              {formatNumber(dispatchIssueCount, locale)}
            </span>
          </TabsTrigger>
        </TabsList>

        <TabsContent value='channels' className='mt-0'>
          <ChannelAlertsList
            alerts={props.channelAlerts}
            isSuperAdmin
            locale={locale}
          />
        </TabsContent>

        <TabsContent value='audit' className='mt-0'>
          <AuditAlertsList
            items={props.incidents?.recent_audit_alerts ?? []}
            locale={locale}
          />
        </TabsContent>

        <TabsContent value='dispatch' className='mt-0'>
          <DispatchIssuesList
            pushFailures={props.incidents?.recent_push_failures ?? []}
            syncIssues={props.incidents?.recent_sync_issues ?? []}
            locale={locale}
          />
        </TabsContent>
      </Tabs>
    </PanelWrapper>
  )
}
