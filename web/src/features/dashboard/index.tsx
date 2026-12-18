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
import { getRouteApi, useNavigate } from '@tanstack/react-router'
import { useCallback, useMemo, lazy, Suspense } from 'react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { FadeIn } from '@/components/page-transition'
import { Skeleton } from '@/components/ui/skeleton'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { OverviewDashboard } from './components/overview/overview-dashboard'
import {
  type DashboardSectionId,
  DASHBOARD_DEFAULT_SECTION,
  DASHBOARD_SECTION_IDS,
} from './section-registry'

const route = getRouteApi('/_authenticated/dashboard/$section')

const LazyChannelTotalsDashboard = lazy(() =>
  import('./components/models/channel-totals-dashboard').then((m) => ({
    default: m.ChannelTotalsDashboard,
  }))
)

const LazySettlementRecordsDashboard = lazy(() =>
  import('./components/settlements/settlement-records-dashboard').then((m) => ({
    default: m.SettlementRecordsDashboard,
  }))
)

const LazyDailyStatementsDashboard = lazy(() =>
  import('./components/statements/daily-statements-dashboard').then((m) => ({
    default: m.DailyStatementsDashboard,
  }))
)

const LazySupplyAnalyticsDashboard = lazy(() =>
  import('./components/supply/supply-analytics-dashboard').then((m) => ({
    default: m.SupplyAnalyticsDashboard,
  }))
)

const LazyDownstreamAnalyticsDashboard = lazy(() =>
  import('./components/downstreams/downstream-analytics-dashboard').then(
    (m) => ({
      default: m.DownstreamAnalyticsDashboard,
    })
  )
)

const LazyDispatchAnalyticsDashboard = lazy(() =>
  import('./components/operations/dispatch-analytics-dashboard').then((m) => ({
    default: m.DispatchAnalyticsDashboard,
  }))
)

function AnalyticsSectionFallback() {
  return (
    <div className='space-y-4'>
      <div className='grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4'>
        {['kpi-1', 'kpi-2', 'kpi-3', 'kpi-4'].map((key) => (
          <Skeleton key={key} className='h-32 rounded-2xl' />
        ))}
      </div>
      <div className='overflow-hidden rounded-2xl border'>
        <div className='flex items-center justify-between border-b px-4 py-3 sm:px-5'>
          <Skeleton className='h-5 w-40' />
          <Skeleton className='h-8 w-48' />
        </div>
        <div className='h-72 p-4'>
          <Skeleton className='h-full w-full rounded-xl' />
        </div>
      </div>
    </div>
  )
}

const SECTION_META: Record<DashboardSectionId, { titleKey: string }> = {
  overview: { titleKey: 'Overview' },
  totals: { titleKey: 'Consumption totals' },
  settlements: { titleKey: 'Settlement records' },
  statements: { titleKey: 'Daily statements' },
  supply: { titleKey: 'Channel supply' },
  downstreams: { titleKey: 'Downstream analytics' },
  operations: { titleKey: 'Dispatch & sync' },
}

export function Dashboard() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const params = route.useParams()
  const search = route.useSearch() as { user_id?: number } | undefined
  const userRole = useAuthStore((state) => state.auth.user?.role)
  const activeSection = (params.section ??
    DASHBOARD_DEFAULT_SECTION) as DashboardSectionId

  const meta = SECTION_META[activeSection] ?? SECTION_META.overview
  const isSuperAdmin = Boolean(userRole && userRole >= ROLE.SUPER_ADMIN)
  const isAdmin = Boolean(userRole && userRole >= ROLE.ADMIN)

  const visibleSections = useMemo(
    () =>
      DASHBOARD_SECTION_IDS.filter((section) => {
        if (section === 'overview') return false
        if (
          section === 'totals' ||
          section === 'settlements' ||
          section === 'statements' ||
          section === 'supply'
        ) {
          return isAdmin
        }
        return isSuperAdmin
      }),
    [isAdmin, isSuperAdmin]
  )

  const handleSectionChange = useCallback(
    (section: string) => {
      void navigate({
        to: '/dashboard/$section',
        params: { section: section as DashboardSectionId },
      })
    },
    [navigate]
  )

  const showSectionTabs =
    activeSection !== 'overview' && visibleSections.length > 1

  if (activeSection === 'overview') {
    return <OverviewDashboard />
  }

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t(meta.titleKey)}</SectionPageLayout.Title>
      <SectionPageLayout.Content>
        <div className='space-y-3 sm:space-y-4'>
          {showSectionTabs && (
            <div className='flex flex-wrap items-center justify-between gap-1.5 sm:gap-2'>
              <Tabs value={activeSection} onValueChange={handleSectionChange}>
                <TabsList className='max-w-full flex-wrap justify-start group-data-horizontal/tabs:h-auto'>
                  {visibleSections.map((section) => (
                    <TabsTrigger key={section} value={section}>
                      {t(SECTION_META[section].titleKey)}
                    </TabsTrigger>
                  ))}
                </TabsList>
              </Tabs>
            </div>
          )}

          {activeSection === 'totals' && (
            <FadeIn>
              <Suspense fallback={<AnalyticsSectionFallback />}>
                <LazyChannelTotalsDashboard />
              </Suspense>
            </FadeIn>
          )}

          {activeSection === 'settlements' && (
            <FadeIn>
              <Suspense fallback={<AnalyticsSectionFallback />}>
                <LazySettlementRecordsDashboard
                  initialUserId={search?.user_id}
                />
              </Suspense>
            </FadeIn>
          )}

          {activeSection === 'statements' && (
            <FadeIn>
              <Suspense fallback={<AnalyticsSectionFallback />}>
                <LazyDailyStatementsDashboard />
              </Suspense>
            </FadeIn>
          )}

          {activeSection === 'supply' && (
            <FadeIn>
              <Suspense fallback={<AnalyticsSectionFallback />}>
                <LazySupplyAnalyticsDashboard />
              </Suspense>
            </FadeIn>
          )}

          {activeSection === 'downstreams' && (
            <FadeIn>
              <Suspense fallback={<AnalyticsSectionFallback />}>
                <LazyDownstreamAnalyticsDashboard />
              </Suspense>
            </FadeIn>
          )}

          {activeSection === 'operations' && (
            <FadeIn>
              <Suspense fallback={<AnalyticsSectionFallback />}>
                <LazyDispatchAnalyticsDashboard />
              </Suspense>
            </FadeIn>
          )}
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
