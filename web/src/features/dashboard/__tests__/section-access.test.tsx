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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
} from '@tanstack/react-router'
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { Route as DashboardSectionRoute } from '@/routes/_authenticated/dashboard/$section'
import { useAuthStore } from '@/stores/auth-store'

import { Dashboard } from '..'

vi.mock('@visactor/react-vchart', () => ({ VChart: () => null }))
vi.mock('@visactor/vchart', () => ({
  ThemeManager: { setCurrentTheme: vi.fn() },
}))

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  useAuthStore.setState(useAuthStore.getInitialState(), true)
  window.localStorage.clear()
})

async function renderDashboardSection(section: string, role: number) {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'alice', role })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      quota_per_unit: 500000,
      data: {
        metric: 'channel_sync_delta',
        updated_at: Math.floor(Date.now() / 1000),
        window_start: Math.floor(Date.now() / 1000) - 300,
        window_end: Math.floor(Date.now() / 1000),
        error: '',
        recent_error: '',
        all_users: role >= ROLE.SUPER_ADMIN,
        sources: [],
        users: [],
      },
    },
  })

  const rootRoute = createRootRoute({ component: Outlet })
  const authenticatedRoute = createRoute({
    getParentRoute: () => rootRoute,
    id: '_authenticated',
    component: Outlet,
  })
  const sectionRoute = createRoute({
    getParentRoute: () => authenticatedRoute,
    path: '/dashboard/$section',
    component: Dashboard,
  })
  const routeTree = rootRoute.addChildren([
    authenticatedRoute.addChildren([sectionRoute]),
  ])
  const router = createRouter({
    routeTree,
    history: createMemoryHistory({ initialEntries: [`/dashboard/${section}`] }),
  })
  await router.load()

  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
}

function runBeforeLoad(section: string, role: number) {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'alice', role })
  const beforeLoad = DashboardSectionRoute.options.beforeLoad
  if (!beforeLoad) {
    throw new Error('Expected dashboard section route to define beforeLoad')
  }
  return beforeLoad({ params: { section } } as Parameters<typeof beforeLoad>[0])
}

describe('dashboard section tabs visibility', () => {
  it('hides the section tab bar on totals for admins', async () => {
    await renderDashboardSection('totals', ROLE.ADMIN)

    expect(
      await screen.findByRole('heading', { name: 'Consumption totals' })
    ).toBeInTheDocument()
    expect(screen.queryByRole('tablist')).not.toBeInTheDocument()
    expect(
      screen.queryByRole('tab', { name: 'Model Call Analytics' })
    ).not.toBeInTheDocument()
    expect(screen.queryByRole('tab', { name: 'Flow' })).not.toBeInTheDocument()
    expect(
      screen.queryByRole('tab', { name: 'User Analytics' })
    ).not.toBeInTheDocument()
  })

  it('shows all four analytics tabs on totals for super admins', async () => {
    await renderDashboardSection('totals', ROLE.SUPER_ADMIN)

    expect(
      await screen.findByRole('heading', { name: 'Consumption totals' })
    ).toBeInTheDocument()
    const tabs = screen.getAllByRole('tab').map((tab) => tab.textContent)
    expect(tabs).toEqual([
      'Consumption totals',
      'Model Call Analytics',
      'Flow',
      'User Analytics',
    ])
  })
})

describe('dashboard section route guard', () => {
  it.each([
    ['models', ROLE.USER],
    ['models', ROLE.ADMIN],
    ['flow', ROLE.USER],
    ['flow', ROLE.ADMIN],
    ['users', ROLE.USER],
    ['users', ROLE.ADMIN],
    ['totals', ROLE.USER],
  ])(
    'redirects unauthorized access on %s for role %d to /403',
    (section, role) => {
      let thrown: unknown
      try {
        runBeforeLoad(section, role)
      } catch (error) {
        thrown = error
      }
      expect(thrown).toMatchObject({
        options: { to: '/403' },
      })
    }
  )

  it.each([
    ['totals', ROLE.ADMIN],
    ['totals', ROLE.SUPER_ADMIN],
    ['models', ROLE.SUPER_ADMIN],
    ['flow', ROLE.SUPER_ADMIN],
    ['users', ROLE.SUPER_ADMIN],
    ['overview', ROLE.USER],
  ])('allows authorized access on %s for role %d', (section, role) => {
    expect(() => runBeforeLoad(section, role)).not.toThrow()
  })
})
