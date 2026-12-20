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
import {
  AlertTriangle,
  ArrowUpRight,
  CheckCircle2,
  Coins,
  RadioTower,
  Send,
  ShieldAlert,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { StaggerContainer, StaggerItem } from '@/components/page-transition'
import { Button } from '@/components/ui/button'
import type { HubOverviewData } from '@/features/dashboard/api'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'

import { StatCard, type StatCardDetail } from '../ui/stat-card'
import {
  formatOverviewMoney,
  formatOverviewTimestamp,
  getRecentStatusKey,
} from './format'

interface HubKpiGridProps {
  data?: HubOverviewData
  loading: boolean
  isSuperAdmin: boolean
}

function CardJumpAction(props: {
  target: 'channels' | 'supply' | 'totals' | 'audit' | 'dispatcher'
  label: string
}) {
  let linkElement = <Link to='/channels' />
  if (props.target === 'supply') {
    linkElement = (
      <Link to='/dashboard/$section' params={{ section: 'supply' }} />
    )
  } else if (props.target === 'totals') {
    linkElement = (
      <Link to='/dashboard/$section' params={{ section: 'totals' }} />
    )
  } else if (props.target === 'audit') {
    linkElement = <Link to='/usage-logs/audit' />
  } else if (props.target === 'dispatcher') {
    linkElement = (
      <Link
        to='/system-settings/operations/$section'
        params={{ section: 'dispatcher' }}
      />
    )
  }

  return (
    <Button
      variant='ghost'
      size='icon'
      className='text-muted-foreground hover:text-foreground size-7'
      aria-label={props.label}
      render={linkElement}
    >
      <ArrowUpRight className='size-3.5' aria-hidden='true' />
    </Button>
  )
}

export function HubKpiGrid(props: HubKpiGridProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const channels = props.data?.channels
  const consumption = props.data?.consumption
  const dispatcher = props.data?.dispatcher
  const incidents = props.data?.incidents
  const quotaPerUnit = props.data?.quota_per_unit ?? 500000

  const enabledTotalValue = channels
    ? `${formatNumber(channels.enabled, locale)} / ${formatNumber(channels.total, locale)}`
    : '—'

  const autoDisabledCount = channels?.auto_disabled ?? 0
  const stagingCount = channels?.staging ?? 0
  const deadCount = channels?.dead ?? 0
  const manualDisabledCount = channels?.manually_disabled ?? 0
  const azureTotal = channels?.azure_total ?? 0
  const azureProbed = channels?.azure_probed ?? 0
  const openaiTotal = channels?.openai_total ?? 0
  const openaiProbed = channels?.openai_probed ?? 0
  const addedToday = channels?.added_today ?? 0
  const azureAddedToday = channels?.azure_added_today ?? 0

  const channelDetails: StatCardDetail[] = [
    {
      label: t('Added today'),
      value:
        azureAddedToday > 0
          ? t('+{{total}} (Azure +{{azure}})', {
              total: formatNumber(addedToday, locale),
              azure: formatNumber(azureAddedToday, locale),
            })
          : `+${formatNumber(addedToday, locale)}`,
      tone: addedToday > 0 ? 'success' : 'muted',
    },
    {
      label: t('Auto-disabled'),
      value: formatNumber(autoDisabledCount, locale),
      tone: autoDisabledCount > 0 ? 'destructive' : 'success',
    },
  ]

  const consumptionValue = consumption?.available
    ? formatOverviewMoney(consumption.total_quota, quotaPerUnit, locale)
    : '—'

  let consumptionDescription = t('Downstream statistics are not available yet')
  if (consumption?.available) {
    consumptionDescription = `${t('Last sync')}: ${formatOverviewTimestamp(consumption.updated_at, locale)}`
  }

  const recentDeltaValue =
    consumption?.available && consumption.recent_available
      ? formatOverviewMoney(consumption.recent_quota, quotaPerUnit, locale)
      : '—'
  const recentDeltaTone =
    consumption?.available && consumption.recent_available ? 'success' : 'muted'

  const consumptionDetails: StatCardDetail[] = [
    {
      label: t('Last 5m delta'),
      value:
        consumption?.available && !consumption.recent_available
          ? t(getRecentStatusKey(consumption.recent_status))
          : recentDeltaValue,
      tone: recentDeltaTone,
    },
    {
      label: props.isSuperAdmin ? t('Active suppliers') : t('Channel sources'),
      value: consumption?.available
        ? formatNumber(
            props.isSuperAdmin
              ? (consumption.supplier_count ?? 0)
              : consumption.source_count,
            locale
          )
        : '—',
      tone: 'default',
    },
  ]

  if (props.isSuperAdmin) {
    const deliveredCount = dispatcher?.counts?.ok ?? 0
    const failedMappings = dispatcher?.counts?.failed ?? 0
    const pendingMappings =
      (dispatcher?.counts?.pending ?? 0) + (dispatcher?.counts?.waiting ?? 0)

    let dispatcherValue = t('Disabled')
    if (dispatcher?.enabled) {
      dispatcherValue = dispatcher.running ? t('Running') : t('Enabled')
    }
    const dispatcherDesc = dispatcher
      ? t('{{enabled}}/{{total}} downstreams enabled', {
          enabled: formatNumber(dispatcher.downstream_enabled, locale),
          total: formatNumber(dispatcher.downstream_total, locale),
        })
      : t('Channel dispatcher')

    const dispatcherDetails: StatCardDetail[] = [
      {
        label: t('Delivered'),
        value: formatNumber(deliveredCount, locale),
        tone: 'success',
      },
      {
        label: failedMappings > 0 ? t('Dispatch failed') : t('Queued'),
        value: formatNumber(
          failedMappings > 0 ? failedMappings : pendingMappings,
          locale
        ),
        tone: failedMappings > 0 ? 'destructive' : 'muted',
      },
    ]

    const securityAlerts24h =
      (incidents?.audit_critical_24h ?? 0) + (incidents?.audit_high_24h ?? 0)
    const dispatchErrors24h =
      (incidents?.push_failed_24h ?? 0) + (incidents?.sync_failed_24h ?? 0)
    const totalIncidents24h = securityAlerts24h + dispatchErrors24h

    const incidentDetails: StatCardDetail[] = [
      {
        label: t('Security alerts'),
        value: formatNumber(securityAlerts24h, locale),
        tone: securityAlerts24h > 0 ? 'destructive' : 'success',
      },
      {
        label: t('Push & sync failures'),
        value: formatNumber(dispatchErrors24h, locale),
        tone: dispatchErrors24h > 0 ? 'warning' : 'success',
      },
    ]

    return (
      <StaggerContainer className='grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4'>
        <StaggerItem className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t('Channels active')}
            tooltip={t(
              'Currently enabled channels out of all channels in the hub. Sub-metrics show today’s new uploads and auto-disabled channels needing attention.'
            )}
            value={enabledTotalValue}
            description={
              openaiTotal > 0
                ? t(
                    'Azure probed: {{probed}}/{{total}} · OpenAI probed: {{openaiProbed}}/{{openaiTotal}} · Pending: {{staging}} · Dead: {{dead}}',
                    {
                      probed: formatNumber(azureProbed, locale),
                      total: formatNumber(azureTotal, locale),
                      openaiProbed: formatNumber(openaiProbed, locale),
                      openaiTotal: formatNumber(openaiTotal, locale),
                      staging: formatNumber(stagingCount, locale),
                      dead: formatNumber(deadCount, locale),
                    }
                  )
                : t(
                    'Azure probed: {{probed}}/{{total}} · Pending: {{staging}} · Dead: {{dead}}',
                    {
                      probed: formatNumber(azureProbed, locale),
                      total: formatNumber(azureTotal, locale),
                      staging: formatNumber(stagingCount, locale),
                      dead: formatNumber(deadCount, locale),
                    }
                  )
            }
            icon={RadioTower}
            tone='accent-1'
            iconTone='chart-1'
            details={channelDetails}
            loading={props.loading}
            action={
              <CardJumpAction target='supply' label={t('Channel supply')} />
            }
          />
        </StaggerItem>

        <StaggerItem className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t('Cumulative consumption')}
            tooltip={t(
              'All-time synchronized channel consumption from the usage ledger (not split by month). Matches Consumption totals.'
            )}
            value={consumptionValue}
            description={consumptionDescription}
            icon={Coins}
            tone='accent-2'
            iconTone='chart-2'
            details={consumptionDetails}
            loading={props.loading}
            action={
              <CardJumpAction target='totals' label={t('Consumption totals')} />
            }
          />
        </StaggerItem>

        <StaggerItem className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t('Channel dispatcher')}
            tooltip={t(
              'Runtime state of the built-in Go dispatcher that pushes channels to downstream sites and syncs usage back.'
            )}
            value={dispatcherValue}
            description={dispatcherDesc}
            icon={Send}
            tone='accent-3'
            iconTone={dispatcher?.last_error ? 'destructive' : 'info'}
            details={dispatcherDetails}
            loading={props.loading}
            action={
              <CardJumpAction
                target='dispatcher'
                label={t('Channel dispatcher')}
              />
            }
          />
        </StaggerItem>

        <StaggerItem className='bg-card rounded-2xl border p-4 shadow-xs'>
          <StatCard
            title={t('24h alerts & incidents')}
            tooltip={t(
              'Sum of high/critical security audit events and failed push or sync executions in the last 24 hours.'
            )}
            value={formatNumber(totalIncidents24h, locale)}
            description={
              totalIncidents24h > 0
                ? t('Requires operational review')
                : t('No critical incidents in the last 24 hours')
            }
            icon={ShieldAlert}
            tone='accent-1'
            iconTone={totalIncidents24h > 0 ? 'destructive' : 'success'}
            details={incidentDetails}
            loading={props.loading}
            action={<CardJumpAction target='audit' label={t('Audit Logs')} />}
          />
        </StaggerItem>
      </StaggerContainer>
    )
  }

  const needsAttention = autoDisabledCount > 0
  const supplierHealthValue = needsAttention
    ? t('{{count}} need attention', {
        count: formatNumber(autoDisabledCount, locale),
      })
    : t('Healthy')
  const supplierHealthDesc =
    azureTotal > 0
      ? t('Azure probed: {{probed}}/{{total}}', {
          probed: formatNumber(azureProbed, locale),
          total: formatNumber(azureTotal, locale),
        })
      : t('Active channel availability')

  const supplierHealthDetails: StatCardDetail[] = [
    {
      label: t('Dead / settled'),
      value: formatNumber(deadCount, locale),
      tone: 'muted',
    },
    {
      label: t('Manually disabled'),
      value: formatNumber(manualDisabledCount, locale),
      tone: 'default',
    },
  ]

  return (
    <StaggerContainer className={cn('grid grid-cols-1 gap-3 sm:grid-cols-3')}>
      <StaggerItem className='bg-card rounded-2xl border p-4 shadow-xs'>
        <StatCard
          title={t('My channels')}
          tooltip={t(
            'Enabled channels out of total channels owned by your account and sub-accounts.'
          )}
          value={enabledTotalValue}
          description={t('Enabled out of total uploaded channels')}
          icon={RadioTower}
          tone='accent-1'
          iconTone='chart-1'
          details={channelDetails}
          loading={props.loading}
          action={<CardJumpAction target='channels' label={t('Channels')} />}
        />
      </StaggerItem>

      <StaggerItem className='bg-card rounded-2xl border p-4 shadow-xs'>
        <StatCard
          title={t('Cumulative consumption')}
          tooltip={t(
            'All-time synchronized consumption of channels owned by your account and sub-accounts since account start.'
          )}
          value={consumptionValue}
          description={consumptionDescription}
          icon={Coins}
          tone='accent-2'
          iconTone='chart-2'
          details={consumptionDetails}
          loading={props.loading}
          action={
            <CardJumpAction target='totals' label={t('Consumption totals')} />
          }
        />
      </StaggerItem>

      <StaggerItem className='bg-card rounded-2xl border p-4 shadow-xs'>
        <StatCard
          title={t('Supply status')}
          tooltip={t(
            'Overall availability of your uploaded channels. Auto-disabled channels require checking ban reasons or replacing keys.'
          )}
          value={supplierHealthValue}
          description={supplierHealthDesc}
          icon={needsAttention ? AlertTriangle : CheckCircle2}
          tone='accent-3'
          iconTone={needsAttention ? 'warning' : 'success'}
          details={supplierHealthDetails}
          loading={props.loading}
          action={<CardJumpAction target='channels' label={t('Channels')} />}
        />
      </StaggerItem>
    </StaggerContainer>
  )
}
