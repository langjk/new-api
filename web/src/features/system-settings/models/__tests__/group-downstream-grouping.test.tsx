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
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { assert, describe, expect, it } from 'vitest'

import type { DispatcherConfig } from '../../operations/dispatcher-api'
import {
  OTHER_SITE_KEY,
  orderDownstreamSiteKeys,
  resolveGroupDownstream,
} from '../group-downstream'
import { GroupRatioVisualEditor } from '../group-ratio-visual-editor'

function makeDispatcherConfig(
  overrides: Partial<DispatcherConfig> = {}
): DispatcherConfig {
  return {
    revision: 'rev-1',
    enabled: true,
    poll_interval_seconds: 5,
    delivery_batch: 200,
    retry_max_attempts: 8,
    retry_base_delay_seconds: 5,
    retry_max_delay_seconds: 1800,
    idempotency_name_check: true,
    usage_sync_enabled: true,
    usage_sync_interval_seconds: 300,
    usage_dead_handling: true,
    usage_dead_group: '已死',
    dispatch_info_enabled: true,
    quota_per_unit: 500000,
    group_sync_enabled: false,
    group_sync_interval_seconds: 86400,
    group_sync_default_ratio: 1,
    group_sync_skip: [],
    azure_sync_enabled: true,
    azure_sync_interval_seconds: 21600,
    openai_sync_enabled: true,
    openai_sync_interval_seconds: 21600,
    azure_default_api_version: '2025-04-01-preview',
    azure_guard_enabled: false,
    azure_guard_keyword: '高等级',
    azure_guard_min_tier: 5,
    dashboard_sync_enabled: true,
    dashboard_sync_interval_seconds: 300,
    routing_mode: 'prefix',
    route_separator: '-',
    route_prefixes: {
      brivio: 'brivio',
      man: 'man',
    },
    route_direct: {},
    route_type: {},
    routes: [],
    unmatched_policy: 'skip',
    transform_name_prefix: 'mang-',
    downstreams: [
      {
        name: 'brivio',
        base_url: 'https://brivio.example.com/v1',
        auth_mode: 'token',
        user_id: '1',
        send_user_header: true,
        enabled: true,
        proxy: '',
        statistics_mode: 'data',
      },
      {
        name: 'man',
        base_url: 'https://man.example.net',
        auth_mode: 'token',
        user_id: '2',
        send_user_header: true,
        enabled: false,
        proxy: '',
        statistics_mode: 'data',
      },
    ],
    ...overrides,
  }
}

function EditorFixture(props: {
  initialGroupRatio?: string
  initialUsable?: string
  dispatcherConfig?: DispatcherConfig | null
}) {
  const [settings, setSettings] = useState<Record<string, string>>({
    GroupRatio:
      props.initialGroupRatio ??
      JSON.stringify({
        'brivio-vertex-gemini4-1207': 1,
        'brivio-AIStudio-1205': 0.8,
        'man-azure_swedencentral': 1.2,
        default: 1,
      }),
    TopupGroupRatio: '{}',
    UserUsableGroups:
      props.initialUsable ??
      JSON.stringify({
        'brivio-vertex-gemini4-1207': 'Vertex Gemini',
        'brivio-AIStudio-1205': 'AI Studio',
        'man-azure_swedencentral': 'Sweden Central',
        default: 'Standard',
      }),
  })

  return (
    <>
      <GroupRatioVisualEditor
        section='pricing'
        onSectionChange={() => {}}
        defaultUseAutoGroupField={null}
        groupRatio={settings.GroupRatio}
        topupGroupRatio={settings.TopupGroupRatio}
        userUsableGroups={settings.UserUsableGroups}
        groupGroupRatio='{}'
        autoGroups='[]'
        maxTokenAutoGroupsField={null}
        groupSpecialUsableGroup='{}'
        dispatcherConfig={props.dispatcherConfig}
        onChange={(field, value) =>
          setSettings((current) => ({ ...current, [field]: value }))
        }
      />
      <output aria-label='Saved group settings'>
        {JSON.stringify(settings)}
      </output>
    </>
  )
}

describe('group downstream helpers', () => {
  it('resolves prefix routes, direct routes, exact routes, dead groups, and unmatched groups', () => {
    const prefixConfig = makeDispatcherConfig({
      route_direct: { vip_alias: 'brivio-vip-pool' },
    })

    expect(
      resolveGroupDownstream('brivio-vertex-gemini4-1207', prefixConfig)
    ).toEqual({
      site: 'brivio',
      downstreamGroup: 'vertex-gemini4-1207',
      prefix: 'brivio',
      siteDisabled: false,
      baseHost: 'brivio.example.com',
      viaDirectRoute: false,
    })

    expect(
      resolveGroupDownstream('man-azure_swedencentral', prefixConfig)
    ).toEqual({
      site: 'man',
      downstreamGroup: 'azure_swedencentral',
      prefix: 'man',
      siteDisabled: true,
      baseHost: 'man.example.net',
      viaDirectRoute: false,
    })

    expect(resolveGroupDownstream('vip_alias', prefixConfig)).toEqual({
      site: 'brivio',
      downstreamGroup: 'vip-pool',
      prefix: 'brivio',
      siteDisabled: false,
      baseHost: 'brivio.example.com',
      viaDirectRoute: true,
    })

    expect(resolveGroupDownstream('已死', prefixConfig).site).toBeNull()
    expect(resolveGroupDownstream('default', prefixConfig).site).toBeNull()
    expect(resolveGroupDownstream('custom-foo', prefixConfig).site).toBeNull()
    expect(resolveGroupDownstream('brivio-foo', null).site).toBeNull()

    const exactConfig = makeDispatcherConfig({
      routing_mode: 'exact',
      routes: [
        {
          match_group: 'exact-pool',
          downstream: 'man',
          downstream_group: 'azure-east',
        },
      ],
    })
    expect(resolveGroupDownstream('exact-pool', exactConfig)).toEqual({
      site: 'man',
      downstreamGroup: 'azure-east',
      prefix: null,
      siteDisabled: true,
      baseHost: 'man.example.net',
      viaDirectRoute: false,
    })
  })

  it('orders configured downstreams first and places Other groups last', () => {
    const config = makeDispatcherConfig()
    expect(
      orderDownstreamSiteKeys(
        [OTHER_SITE_KEY, 'man', 'extra-site', 'brivio'],
        config
      )
    ).toEqual(['brivio', 'man', 'extra-site', OTHER_SITE_KEY])
  })
})

describe('GroupPricingTable downstream grouping UI', () => {
  it('groups rows by downstream site with host, disabled badge, counts, and site filters', async () => {
    const user = userEvent.setup()
    const config = makeDispatcherConfig()
    render(<EditorFixture dispatcherConfig={config} />)

    const filterGroup = screen.getByRole('group', {
      name: 'Filter by downstream site',
    })
    expect(
      within(filterGroup).getByRole('button', { name: /All/ })
    ).toHaveAttribute('aria-pressed', 'true')
    expect(
      within(filterGroup).getByRole('button', { name: /brivio/ })
    ).toHaveTextContent('brivio(2)')
    expect(
      within(filterGroup).getByRole('button', { name: /man/ })
    ).toHaveTextContent('man(1)')
    expect(
      within(filterGroup).getByRole('button', { name: /Other groups/ })
    ).toHaveTextContent('Other groups(1)')

    const brivioTable = screen.getByRole('table', {
      name: 'Pricing groups for brivio',
    })
    const manTable = screen.getByRole('table', {
      name: 'Pricing groups for man',
    })
    const otherTable = screen.getByRole('table', {
      name: 'Other pricing groups',
    })

    expect(
      within(brivioTable).getByDisplayValue('brivio-vertex-gemini4-1207')
    ).toBeVisible()
    expect(
      within(brivioTable).getByDisplayValue('brivio-AIStudio-1205')
    ).toBeVisible()
    expect(
      within(manTable).getByDisplayValue('man-azure_swedencentral')
    ).toBeVisible()
    expect(within(otherTable).getByDisplayValue('default')).toBeVisible()

    expect(screen.getByText('brivio.example.com')).toBeVisible()
    expect(screen.getByText('man.example.net')).toBeVisible()
    expect(screen.getByText('Disabled')).toBeVisible()

    // Filter to man and delete its only row -> falls back to All
    await user.click(within(filterGroup).getByRole('button', { name: /man/ }))
    expect(
      screen.queryByRole('table', { name: 'Pricing groups for brivio' })
    ).not.toBeInTheDocument()
    const filteredManTable = screen.getByRole('table', {
      name: 'Pricing groups for man',
    })
    await user.click(
      within(filteredManTable).getByRole('button', { name: 'Delete' })
    )
    expect(
      within(filterGroup).getByRole('button', { name: /All/ })
    ).toHaveAttribute('aria-pressed', 'true')
    expect(
      screen.getByRole('table', { name: 'Pricing groups for brivio' })
    ).toBeVisible()
  })

  it('supports collapse/expand all and auto-expands matching sections during search', async () => {
    const user = userEvent.setup()
    render(<EditorFixture dispatcherConfig={makeDispatcherConfig()} />)

    await user.click(screen.getByRole('button', { name: 'Collapse All' }))
    expect(
      screen.queryByRole('table', { name: 'Pricing groups for brivio' })
    ).not.toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Expand All' })
    ).toBeInTheDocument()

    // Searching expands matching collapsed sections and updates pill counts
    const search = screen.getByRole('textbox', {
      name: 'Search groups by name or description',
    })
    await user.type(search, 'swedencentral')
    expect(
      screen.getByRole('table', { name: 'Pricing groups for man' })
    ).toBeVisible()
    expect(
      screen.queryByRole('table', { name: 'Pricing groups for brivio' })
    ).not.toBeInTheDocument()

    const filterGroup = screen.getByRole('group', {
      name: 'Filter by downstream site',
    })
    expect(
      within(filterGroup).getByRole('button', { name: /All/ })
    ).toHaveTextContent('All (1)')
    expect(
      within(filterGroup).getByRole('button', { name: /brivio/ })
    ).toHaveTextContent('brivio(0)')
    expect(
      within(filterGroup).getByRole('button', { name: /man/ })
    ).toHaveTextContent('man(1)')

    await user.click(screen.getByRole('button', { name: 'Clear search' }))
    await user.click(screen.getByRole('button', { name: 'Expand All' }))
    expect(
      screen.getByRole('table', { name: 'Pricing groups for brivio' })
    ).toBeVisible()
  })

  it('prefills downstream prefix when adding while filtered or via section Add button', async () => {
    const user = userEvent.setup()
    render(<EditorFixture dispatcherConfig={makeDispatcherConfig()} />)

    await user.click(screen.getByRole('button', { name: 'Add group to man' }))
    const manTable = screen.getByRole('table', {
      name: 'Pricing groups for man',
    })
    expect(within(manTable).getByDisplayValue('man-group_1')).toBeVisible()

    const filterGroup = screen.getByRole('group', {
      name: 'Filter by downstream site',
    })
    await user.click(
      within(filterGroup).getByRole('button', { name: /brivio/ })
    )
    await user.click(screen.getByRole('button', { name: 'Add group' }))

    const brivioTable = screen.getByRole('table', {
      name: 'Pricing groups for brivio',
    })
    expect(
      within(brivioTable).getByDisplayValue('brivio-group_1')
    ).toBeVisible()

    const saved = JSON.parse(
      screen.getByRole('status', { name: 'Saved group settings' })
        .textContent ?? '{}'
    )
    expect(JSON.parse(saved.GroupRatio)).toHaveProperty('man-group_1', 1)
    expect(JSON.parse(saved.GroupRatio)).toHaveProperty('brivio-group_1', 1)
  })

  it('keeps input focus while renaming across site prefixes and re-buckets on blur', async () => {
    const user = userEvent.setup()
    render(<EditorFixture dispatcherConfig={makeDispatcherConfig()} />)

    const otherTable = screen.getByRole('table', {
      name: 'Other pricing groups',
    })
    const input = within(otherTable).getByDisplayValue('default')
    await user.click(input)
    await user.clear(input)
    await user.type(input, 'brivio-renamed')

    expect(input).toHaveFocus()
    expect(input).toHaveValue('brivio-renamed')
    expect(
      within(
        screen.getByRole('table', { name: 'Other pricing groups' })
      ).getByDisplayValue('brivio-renamed')
    ).toBe(input)

    await user.tab()

    const brivioTable = screen.getByRole('table', {
      name: 'Pricing groups for brivio',
    })
    expect(
      within(brivioTable).getByDisplayValue('brivio-renamed')
    ).toBeVisible()
    expect(
      screen.queryByRole('table', { name: 'Other pricing groups' })
    ).not.toBeInTheDocument()
  })

  it('shows downstream site and group in GroupDetailSheet for matched groups only', async () => {
    const user = userEvent.setup()
    render(<EditorFixture dispatcherConfig={makeDispatcherConfig()} />)

    const brivioTable = screen.getByRole('table', {
      name: 'Pricing groups for brivio',
    })
    const brivioRow = within(brivioTable)
      .getByDisplayValue('brivio-vertex-gemini4-1207')
      .closest('tr')
    assert(brivioRow)
    await user.click(within(brivioRow).getByRole('button', { name: 'Details' }))

    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText('Downstream site')).toBeVisible()
    expect(within(dialog).getByText('Downstream group')).toBeVisible()
    expect(within(dialog).getByText('vertex-gemini4-1207')).toBeVisible()

    await user.keyboard('{Escape}')

    const otherTable = screen.getByRole('table', {
      name: 'Other pricing groups',
    })
    const defaultRow = within(otherTable)
      .getByDisplayValue('default')
      .closest('tr')
    assert(defaultRow)
    await user.click(
      within(defaultRow).getByRole('button', { name: 'Details' })
    )

    const otherDialog = await screen.findByRole('dialog')
    expect(
      within(otherDialog).queryByText('Downstream site')
    ).not.toBeInTheDocument()
    expect(
      within(otherDialog).queryByText('Downstream group')
    ).not.toBeInTheDocument()
  })

  it('falls back to flat Pricing groups table when no rows match a downstream', () => {
    render(
      <EditorFixture
        initialGroupRatio='{"default":1,"vip":0.8}'
        initialUsable='{"default":"Std","vip":"VIP"}'
        dispatcherConfig={makeDispatcherConfig()}
      />
    )

    expect(
      screen.queryByRole('group', { name: 'Filter by downstream site' })
    ).not.toBeInTheDocument()
    expect(screen.getByRole('table', { name: 'Pricing groups' })).toBeVisible()
  })
})
