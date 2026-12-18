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
import { Link } from '@tanstack/react-router'
import {
  ClipboardList,
  Coins,
  Globe,
  LayoutDashboard,
  RadioTower,
  Receipt,
  RefreshCw,
  RotateCw,
  Send,
  Settings,
  ShieldCheck,
  SlidersHorizontal,
  User,
  type LucideIcon,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import {
  CardStaggerContainer,
  CardStaggerItem,
} from '@/components/page-transition'
import { Button } from '@/components/ui/button'
import { getHubOverview } from '@/features/dashboard/api'
import { ROLE } from '@/lib/roles'
import { createServerError } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

import { useDashboardContentVisibility } from '../../hooks/use-status-data'
import { DashboardGuide } from '../ui/dashboard-guide'
import { AnnouncementsPanel } from './announcements-panel'
import { AttentionPanel } from './attention-panel'
import { DispatcherHealthPanel } from './dispatcher-health-panel'
import { FAQPanel } from './faq-panel'
import { HubKpiGrid } from './hub-kpi-grid'
import { SupplierWorkflowCard } from './supplier-workflow-card'

interface HubShortcut {
  key: string
  labelKey: string
  icon: LucideIcon
  renderLink: () => React.ReactElement
}

const ROOT_SHORTCUTS: HubShortcut[] = [
  {
    key: 'channels',
    labelKey: 'Channels',
    icon: RadioTower,
    renderLink: () => <Link to='/channels' />,
  },
  {
    key: 'totals',
    labelKey: 'Consumption totals',
    icon: Coins,
    renderLink: () => (
      <Link to='/dashboard/$section' params={{ section: 'totals' }} />
    ),
  },
  {
    key: 'settlements',
    labelKey: 'Settlement records',
    icon: Receipt,
    renderLink: () => (
      <Link to='/dashboard/$section' params={{ section: 'settlements' }} />
    ),
  },
  {
    key: 'supply',
    labelKey: 'Channel supply',
    icon: RadioTower,
    renderLink: () => (
      <Link to='/dashboard/$section' params={{ section: 'supply' }} />
    ),
  },
  {
    key: 'downstreams',
    labelKey: 'Downstream analytics',
    icon: LayoutDashboard,
    renderLink: () => (
      <Link to='/dashboard/$section' params={{ section: 'downstreams' }} />
    ),
  },
  {
    key: 'operations',
    labelKey: 'Dispatch & sync',
    icon: RefreshCw,
    renderLink: () => (
      <Link to='/dashboard/$section' params={{ section: 'operations' }} />
    ),
  },
  {
    key: 'push',
    labelKey: 'Push Logs',
    icon: Send,
    renderLink: () => <Link to='/usage-logs/push' />,
  },
  {
    key: 'sync',
    labelKey: 'Sync Logs',
    icon: RefreshCw,
    renderLink: () => <Link to='/usage-logs/sync' />,
  },
  {
    key: 'audit',
    labelKey: 'Audit Logs',
    icon: ClipboardList,
    renderLink: () => <Link to='/usage-logs/audit' />,
  },
  {
    key: 'dispatcher',
    labelKey: 'Channel dispatcher',
    icon: Settings,
    renderLink: () => (
      <Link
        to='/system-settings/operations/$section'
        params={{ section: 'dispatcher' }}
      />
    ),
  },
  {
    key: 'azure-tiers',
    labelKey: 'Azure Tier table',
    icon: SlidersHorizontal,
    renderLink: () => (
      <Link
        to='/system-settings/operations/$section'
        params={{ section: 'azure-tiers' }}
      />
    ),
  },
  {
    key: 'proxy-pool',
    labelKey: 'Channel proxy pool',
    icon: Globe,
    renderLink: () => (
      <Link
        to='/system-settings/operations/$section'
        params={{ section: 'proxy-pool' }}
      />
    ),
  },
]

function RootShortcutsBar() {
  const { t } = useTranslation()

  return (
    <section className='bg-card rounded-2xl border p-4 shadow-xs'>
      <div className='mb-3 flex items-center justify-between gap-2'>
        <h3 className='text-sm font-semibold'>{t('Quick operations')}</h3>
        <span className='text-muted-foreground text-xs'>
          {t('Jump directly to management views and logs')}
        </span>
      </div>
      <div className='flex flex-wrap gap-2'>
        {ROOT_SHORTCUTS.map((item) => {
          const Icon = item.icon
          return (
            <Button
              key={item.key}
              variant='outline'
              size='sm'
              className='h-8 gap-1.5 text-xs'
              render={item.renderLink()}
            >
              <Icon className='size-3.5' aria-hidden='true' />
              <span>{t(item.labelKey)}</span>
            </Button>
          )
        })}
      </div>
    </section>
  )
}

function BasicUserWelcomeCard() {
  const { t } = useTranslation()

  return (
    <section className='bg-card rounded-2xl border p-5 shadow-xs'>
      <div className='flex flex-wrap items-center justify-between gap-4'>
        <div className='space-y-1'>
          <h3 className='text-base font-semibold'>{t('Account overview')}</h3>
          <p className='text-muted-foreground text-sm'>
            {t('Manage your profile, security settings, and platform notices.')}
          </p>
        </div>
        <div className='flex flex-wrap items-center gap-2'>
          <Button size='sm' variant='outline' render={<Link to='/profile' />}>
            <User data-icon='inline-start' />
            {t('Profile')}
          </Button>
          <Button size='sm' variant='outline' render={<Link to='/security' />}>
            <ShieldCheck data-icon='inline-start' />
            {t('Security & Access')}
          </Button>
        </div>
      </div>
    </section>
  )
}

export function OverviewDashboard() {
  const { t } = useTranslation()
  const user = useAuthStore((state) => state.auth.user)
  const { announcements: showAnnouncementsPanel, faq: showFAQPanel } =
    useDashboardContentVisibility()

  const isAdmin = Boolean(user?.role && user.role >= ROLE.ADMIN)
  const isSuperAdmin = Boolean(user?.role && user.role >= ROLE.SUPER_ADMIN)

  const overviewQuery = useQuery({
    queryKey: ['dashboard', 'hub-overview', user?.id ?? 0, user?.role ?? 0],
    queryFn: async ({ signal }) => {
      const response = await getHubOverview(signal)
      if (!response.success || !response.data) {
        throw createServerError(response, t('Failed to load overview data'))
      }
      return response.data
    },
    enabled: isAdmin,
    refetchInterval: 60_000,
    staleTime: 30_000,
    meta: { errorToast: false },
  })

  const overview = overviewQuery.data
  const showNotices = showAnnouncementsPanel || showFAQPanel

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Overview')}</SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        {isAdmin && (
          <div className='flex items-center gap-2'>
            <Button
              variant='ghost'
              size='sm'
              className='h-8 gap-1.5 text-xs'
              disabled={overviewQuery.isFetching}
              onClick={() => {
                void overviewQuery.refetch()
              }}
            >
              <RotateCw
                className={cn(
                  'size-3.5',
                  overviewQuery.isFetching && 'animate-spin'
                )}
                aria-hidden='true'
              />
              <span>{t('Refresh')}</span>
            </Button>
            <Button
              size='sm'
              variant='outline'
              className='h-8 text-xs'
              render={<Link to='/channels' />}
            >
              {t('Channels')}
            </Button>
            <Button
              size='sm'
              className='h-8 text-xs'
              render={
                <Link to='/dashboard/$section' params={{ section: 'totals' }} />
              }
            >
              {t('Consumption totals')}
            </Button>
          </div>
        )}
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <div className='flex flex-col gap-4'>
          {!isAdmin && <BasicUserWelcomeCard />}

          {isAdmin && overviewQuery.isError && (
            <ErrorState
              title={t('Failed to load overview data')}
              onRetry={() => {
                void overviewQuery.refetch()
              }}
            />
          )}

          {isAdmin && !overviewQuery.isError && (
            <>
              <DashboardGuide
                summary={t(
                  'Quick map of hub metrics and how each dashboard tab organizes channel inventory, consumption, statements, and settlements.'
                )}
                items={
                  isSuperAdmin
                    ? [
                        {
                          title: t('Consumption totals & Settlements'),
                          description: t(
                            'Consumption totals shows all-time synced channel usage from account start; Settlement records logs manual payouts and reconciles unsettled balances.'
                          ),
                        },
                        {
                          title: t('Daily statements vs Downstream analytics'),
                          description: t(
                            'Daily statements locks per-day consumption at 00:05 UTC+8 from the channel ledger; Downstream analytics aggregates hourly site-level model and request reports.'
                          ),
                        },
                        {
                          title: t('Channel supply & Dispatch'),
                          description: t(
                            'Channel supply tracks live inventory, today’s uploads, and Azure tiers; Dispatch & sync monitors delivery mappings, push reliability, and sync jobs.'
                          ),
                        },
                      ]
                    : [
                        {
                          title: t('Consumption totals'),
                          description: t(
                            'Tracks all-time synchronized consumption across your channels and sub-accounts from account start, along with settled and unsettled balances.'
                          ),
                        },
                        {
                          title: t('Daily statements & Settlements'),
                          description: t(
                            'Daily statements provides continuous day-by-day consumption from account start (locked at 00:05 UTC+8); Settlement records lists admin payout history.'
                          ),
                        },
                        {
                          title: t('Channel supply'),
                          description: t(
                            'Monitors active, pending, auto-disabled, and dead channels under your account, plus today’s uploads and Azure probe breakdown.'
                          ),
                        },
                      ]
                }
              />

              <HubKpiGrid
                data={overview}
                loading={overviewQuery.isPending}
                isSuperAdmin={isSuperAdmin}
              />

              {isSuperAdmin ? (
                <>
                  <CardStaggerContainer className='grid grid-cols-1 gap-4 xl:grid-cols-[minmax(0,1.25fr)_minmax(0,1fr)]'>
                    <CardStaggerItem>
                      <DispatcherHealthPanel
                        dispatcher={overview?.dispatcher}
                        downstreams={overview?.downstreams}
                        quotaPerUnit={overview?.quota_per_unit ?? 500000}
                        loading={overviewQuery.isPending}
                      />
                    </CardStaggerItem>
                    <CardStaggerItem>
                      <AttentionPanel
                        isSuperAdmin
                        loading={overviewQuery.isPending}
                        stagingCount={overview?.channels.staging ?? 0}
                        channelAlerts={overview?.channel_alerts ?? []}
                        incidents={overview?.incidents}
                      />
                    </CardStaggerItem>
                  </CardStaggerContainer>

                  <RootShortcutsBar />
                </>
              ) : (
                <>
                  <SupplierWorkflowCard data={overview} />
                  <AttentionPanel
                    isSuperAdmin={false}
                    loading={overviewQuery.isPending}
                    stagingCount={overview?.channels.staging ?? 0}
                    channelAlerts={overview?.channel_alerts ?? []}
                  />
                </>
              )}
            </>
          )}

          {showNotices && (
            <CardStaggerContainer
              className={cn(
                'grid grid-cols-1 gap-4',
                showAnnouncementsPanel && showFAQPanel && 'lg:grid-cols-2'
              )}
            >
              {showAnnouncementsPanel && (
                <CardStaggerItem>
                  <AnnouncementsPanel />
                </CardStaggerItem>
              )}
              {showFAQPanel && (
                <CardStaggerItem>
                  <FAQPanel />
                </CardStaggerItem>
              )}
            </CardStaggerContainer>
          )}
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
