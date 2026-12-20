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
import { AlertCircle, ArrowUpRight, Send } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { StatusBadge, type StatusVariant } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { IconBadge } from '@/components/ui/icon-badge'
import type {
  HubOverviewDispatcher,
  HubOverviewDownstream,
} from '@/features/dashboard/api'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { PanelWrapper } from '../ui/panel-wrapper'
import { formatOverviewMoney, formatOverviewTimestamp } from './format'

interface DispatcherHealthPanelProps {
  dispatcher?: HubOverviewDispatcher
  downstreams?: HubOverviewDownstream[]
  quotaPerUnit: number
  loading: boolean
}

function getDownstreamBadge(
  site: HubOverviewDownstream,
  t: (key: string) => string
): { label: string; variant: StatusVariant } {
  if (!site.enabled) {
    return { label: t('Disabled'), variant: 'neutral' }
  }
  if (site.error) {
    return { label: t('Sync error'), variant: 'danger' }
  }
  if (site.statistics_mode === 'none') {
    return { label: t('Push only'), variant: 'info' }
  }
  if (site.updated_at > 0) {
    return { label: t('Healthy'), variant: 'success' }
  }
  return { label: t('Pending sync'), variant: 'warning' }
}

export function DispatcherHealthPanel(props: DispatcherHealthPanelProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const dispatcher = props.dispatcher
  const downstreams = props.downstreams ?? []

  const scheduleRows = [
    {
      key: 'tick',
      label: t('Delivery tick'),
      timestamp: dispatcher?.last_tick_at ?? 0,
    },
    {
      key: 'usage',
      label: t('Usage sync'),
      timestamp: dispatcher?.last_usage_sync_at ?? 0,
    },
    {
      key: 'dashboard',
      label: t('Dashboard sync'),
      timestamp: dispatcher?.last_dashboard_sync_at ?? 0,
    },
    {
      key: 'azure',
      label: t('Azure probe'),
      timestamp: dispatcher?.last_azure_probe_at ?? 0,
    },
    {
      key: 'openai',
      label: t('OpenAI probe'),
      timestamp: dispatcher?.last_openai_probe_at ?? 0,
    },
  ]

  let stateVariant: StatusVariant = 'neutral'
  let stateLabel = t('Disabled')
  if (dispatcher?.enabled) {
    if (dispatcher.last_error) {
      stateVariant = 'danger'
      stateLabel = t('Error')
    } else if (dispatcher.running) {
      stateVariant = 'success'
      stateLabel = t('Running')
    } else {
      stateVariant = 'warning'
      stateLabel = t('Idle')
    }
  }

  return (
    <PanelWrapper
      title={
        <span className='flex items-center gap-2'>
          <IconBadge tone='info' size='sm'>
            <Send />
          </IconBadge>
          <span>{t('Dispatch & downstream health')}</span>
          {!props.loading && (
            <StatusBadge
              label={stateLabel}
              variant={stateVariant}
              showDot
              copyable={false}
            />
          )}
        </span>
      }
      description={t(
        'Background job freshness and downstream site sync status'
      )}
      loading={props.loading}
      height='h-64'
      headerActions={
        <Button
          variant='ghost'
          size='sm'
          className='h-7 gap-1 px-2 text-xs'
          render={
            <Link
              to='/system-settings/operations/$section'
              params={{ section: 'dispatcher' }}
            />
          }
        >
          <span>{t('Configure')}</span>
          <ArrowUpRight className='size-3.5' aria-hidden='true' />
        </Button>
      }
    >
      <div className='space-y-4'>
        {dispatcher?.last_error && (
          <div
            role='alert'
            className='border-destructive/30 bg-destructive/10 text-destructive flex items-start gap-2 rounded-xl border px-3 py-2 text-xs'
          >
            <AlertCircle
              className='mt-0.5 size-3.5 shrink-0'
              aria-hidden='true'
            />
            <span className='line-clamp-2 break-all'>
              {dispatcher.last_error}
            </span>
          </div>
        )}

        <div className='grid grid-cols-2 gap-2 sm:grid-cols-4'>
          {scheduleRows.map((row) => (
            <div key={row.key} className='bg-muted/40 rounded-xl px-3 py-2'>
              <div className='text-muted-foreground truncate text-[11px] font-medium'>
                {row.label}
              </div>
              <div className='text-foreground mt-1 truncate font-mono text-xs font-semibold tabular-nums'>
                {formatOverviewTimestamp(row.timestamp, locale)}
              </div>
            </div>
          ))}
        </div>

        <div className='space-y-2'>
          <div className='flex items-center justify-between gap-2'>
            <span className='text-muted-foreground text-xs font-medium'>
              {t('Downstream sites')}
            </span>
            <div className='flex items-center gap-2'>
              <Button
                variant='link'
                size='sm'
                className='h-auto p-0 text-xs'
                render={<Link to='/usage-logs/push' />}
              >
                {t('Push Logs')}
              </Button>
              <span className='text-muted-foreground/40 text-xs'>·</span>
              <Button
                variant='link'
                size='sm'
                className='h-auto p-0 text-xs'
                render={<Link to='/usage-logs/sync' />}
              >
                {t('Sync Logs')}
              </Button>
            </div>
          </div>

          {downstreams.length === 0 ? (
            <div className='text-muted-foreground rounded-xl border border-dashed px-3 py-5 text-center text-xs'>
              {t('No downstream sites configured')}
            </div>
          ) : (
            <div className='divide-border/60 divide-y rounded-xl border'>
              {downstreams.map((site) => {
                const badge = getDownstreamBadge(site, t)
                return (
                  <div
                    key={site.name}
                    className='flex flex-wrap items-center justify-between gap-2 px-3 py-2.5'
                  >
                    <div className='flex min-w-0 items-center gap-2'>
                      <span className='truncate text-sm font-medium'>
                        {site.name}
                      </span>
                      <StatusBadge
                        label={badge.label}
                        variant={badge.variant}
                        showDot
                        copyable={false}
                      />
                    </div>
                    <div className='text-muted-foreground flex flex-wrap items-center gap-3 text-xs tabular-nums'>
                      {site.statistics_mode !== 'none' && (
                        <span className='text-foreground font-mono font-medium'>
                          {t('24h')}:{' '}
                          {formatOverviewMoney(
                            site.quota_24h,
                            props.quotaPerUnit,
                            locale
                          )}
                        </span>
                      )}
                      {site.requests_24h > 0 && (
                        <span>
                          {formatNumber(site.requests_24h, locale)} {t('req')}
                        </span>
                      )}
                      <span>
                        {formatOverviewTimestamp(site.updated_at, locale)}
                      </span>
                    </div>
                    {site.error && (
                      <p className='text-destructive w-full truncate text-xs'>
                        {site.error}
                      </p>
                    )}
                  </div>
                )
              })}
            </div>
          )}
        </div>
      </div>
    </PanelWrapper>
  )
}
