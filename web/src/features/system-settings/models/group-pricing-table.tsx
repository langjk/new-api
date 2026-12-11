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
import { ChevronDown, Info, Plus, Search, Trash2, X } from 'lucide-react'
import {
  useCallback,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from 'react'
import { useTranslation } from 'react-i18next'

import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table/static/static-data-table'
import { EmptyState } from '@/components/empty-state'
import { dotColorMap, StatusBadge } from '@/components/status-badge'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import { Input } from '@/components/ui/input'
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from '@/components/ui/input-group'
import { toIntlLocale } from '@/i18n/languages'
import { stringToColor } from '@/lib/colors'
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'

import type { DispatcherConfig } from '../operations/dispatcher-api'
import { safeJsonParse } from '../utils/json-parser'
import {
  buildDownstreamSiteMeta,
  getDefaultPrefixForDownstream,
  OTHER_SITE_KEY,
  orderDownstreamSiteKeys,
  resolveGroupDownstream,
  type ResolvedGroupDownstream,
} from './group-downstream'

type GroupPricingRow = {
  _id: string
  name: string
  ratio: string
  topupRatio: string
  selectable: boolean
  description: string
}

type AnalyzedGroupRow = {
  row: GroupPricingRow
  resolved: ResolvedGroupDownstream
  bucketKey: string
}

type GroupPricingTableProps = {
  groupRatio: string
  userUsableGroups: string
  topupGroupRatio: string
  dispatcherConfig?: DispatcherConfig | null
  onChange: (field: string, value: string) => void
  onShowDetail: (name: string) => void
}

const sectionCardClassName = 'min-w-0 shadow-none'
const sectionHeaderClassName = 'gap-2 border-b'

let groupPricingIdCounter = 0
function createGroupPricingId() {
  groupPricingIdCounter += 1
  return `gpr_${groupPricingIdCounter}`
}

function normalizeRatio(value: unknown): number {
  const parsed = Number(value)
  return Number.isFinite(parsed) ? parsed : 1
}

function parseRatioMap(value: string): Record<string, number> {
  return safeJsonParse<Record<string, number>>(value, {
    fallback: {},
    silent: true,
  })
}

function parseUsableMap(value: string): Record<string, string> {
  return safeJsonParse<Record<string, string>>(value, {
    fallback: {},
    silent: true,
  })
}

function buildGroupPricingRows(
  groupRatio: string,
  userUsableGroups: string,
  topupGroupRatio: string
): GroupPricingRow[] {
  const ratioMap = parseRatioMap(groupRatio)
  const usableMap = parseUsableMap(userUsableGroups)
  const topupMap = parseRatioMap(topupGroupRatio)
  const names = new Set([
    ...Object.keys(ratioMap),
    ...Object.keys(usableMap),
    ...Object.keys(topupMap),
  ])

  return [...names].map((name) => ({
    _id: createGroupPricingId(),
    name,
    ratio: String(normalizeRatio(ratioMap[name])),
    topupRatio: Object.hasOwn(topupMap, name) ? String(topupMap[name]) : '',
    selectable: Object.hasOwn(usableMap, name),
    description: String(usableMap[name] ?? ''),
  }))
}

function serializeGroupPricingRows(rows: GroupPricingRow[]) {
  const groupRatio: Record<string, number> = {}
  const userUsableGroups: Record<string, string> = {}
  const topupGroupRatio: Record<string, number> = {}

  for (const row of rows) {
    const name = row.name.trim()
    if (!name) continue
    groupRatio[name] = normalizeRatio(row.ratio)
    if (row.selectable) {
      userUsableGroups[name] = row.description
    }
    const topup = row.topupRatio.trim()
    if (topup !== '' && Number.isFinite(Number(topup))) {
      topupGroupRatio[name] = Number(topup)
    }
  }

  return {
    GroupRatio: JSON.stringify(groupRatio, null, 2),
    UserUsableGroups: JSON.stringify(userUsableGroups, null, 2),
    TopupGroupRatio: JSON.stringify(topupGroupRatio, null, 2),
  }
}

function groupPricingSignature(rows: GroupPricingRow[]): string {
  const serialized = serializeGroupPricingRows(rows)
  return JSON.stringify({
    groupRatio: parseRatioMap(serialized.GroupRatio),
    userUsableGroups: parseUsableMap(serialized.UserUsableGroups),
    topupGroupRatio: parseRatioMap(serialized.TopupGroupRatio),
  })
}

function sourceGroupPricingSignature(
  groupRatio: string,
  userUsableGroups: string,
  topupGroupRatio: string
): string {
  return JSON.stringify({
    groupRatio: parseRatioMap(groupRatio),
    userUsableGroups: parseUsableMap(userUsableGroups),
    topupGroupRatio: parseRatioMap(topupGroupRatio),
  })
}

function nextAvailableGroupName(
  existingNames: Set<string>,
  prefix = ''
): string {
  let index = 1
  let name = `${prefix}group_${index}`
  while (existingNames.has(name)) {
    index += 1
    name = `${prefix}group_${index}`
  }
  return name
}

function getSiteDotClass(siteKey: string): string {
  if (siteKey === OTHER_SITE_KEY) return 'bg-neutral'
  const color = stringToColor(siteKey)
  return (dotColorMap as Record<string, string>)[color] ?? dotColorMap.neutral
}

export function GroupPricingTable(props: GroupPricingTableProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [search, setSearch] = useState('')
  const [selectedSite, setSelectedSite] = useState<string>('all')
  const [collapsedSites, setCollapsedSites] = useState<Record<string, boolean>>(
    {}
  )
  const [editingRowPin, setEditingRowPin] = useState<{
    rowId: string
    bucketKey: string
  } | null>(null)
  const [rows, setRows] = useState<GroupPricingRow[]>(() =>
    buildGroupPricingRows(
      props.groupRatio,
      props.userUsableGroups,
      props.topupGroupRatio
    )
  )

  useEffect(() => {
    const incomingSignature = sourceGroupPricingSignature(
      props.groupRatio,
      props.userUsableGroups,
      props.topupGroupRatio
    )
    setRows((currentRows) => {
      if (groupPricingSignature(currentRows) === incomingSignature) {
        return currentRows
      }
      return buildGroupPricingRows(
        props.groupRatio,
        props.userUsableGroups,
        props.topupGroupRatio
      )
    })
  }, [props.groupRatio, props.userUsableGroups, props.topupGroupRatio])

  const onChange = props.onChange
  const onShowDetail = props.onShowDetail

  const emitRows = useCallback(
    (nextRows: GroupPricingRow[]) => {
      setRows(nextRows)
      const serialized = serializeGroupPricingRows(nextRows)
      onChange('GroupRatio', serialized.GroupRatio)
      onChange('UserUsableGroups', serialized.UserUsableGroups)
      onChange('TopupGroupRatio', serialized.TopupGroupRatio)
    },
    [onChange]
  )

  const updateRow = useCallback(
    (
      id: string,
      field: Exclude<keyof GroupPricingRow, '_id'>,
      value: string | number | boolean
    ) => {
      emitRows(
        rows.map((row) => (row._id === id ? { ...row, [field]: value } : row))
      )
    },
    [emitRows, rows]
  )

  const removeRow = useCallback(
    (id: string) => {
      setEditingRowPin((prev) => (prev?.rowId === id ? null : prev))
      emitRows(rows.filter((row) => row._id !== id))
    },
    [emitRows, rows]
  )

  const duplicateNames = useMemo(() => {
    const counts = new Map<string, number>()
    for (const row of rows) {
      const name = row.name.trim()
      if (!name) continue
      counts.set(name, (counts.get(name) ?? 0) + 1)
    }
    return [...counts.entries()]
      .filter(([, count]) => count > 1)
      .map(([name]) => name)
  }, [rows])

  const analyzedRows = useMemo<AnalyzedGroupRow[]>(() => {
    return rows.map((row) => {
      const resolved = resolveGroupDownstream(row.name, props.dispatcherConfig)
      const bucketKey =
        editingRowPin?.rowId === row._id
          ? editingRowPin.bucketKey
          : (resolved.site ?? OTHER_SITE_KEY)
      return { row, resolved, bucketKey }
    })
  }, [rows, props.dispatcherConfig, editingRowPin])

  const hasDownstreamGroups = useMemo(
    () => analyzedRows.some((item) => item.bucketKey !== OTHER_SITE_KEY),
    [analyzedRows]
  )

  const allSiteKeys = useMemo(
    () =>
      orderDownstreamSiteKeys(
        analyzedRows.map((item) => item.bucketKey),
        props.dispatcherConfig
      ),
    [analyzedRows, props.dispatcherConfig]
  )

  const effectiveSelectedSite =
    selectedSite !== 'all' && allSiteKeys.includes(selectedSite)
      ? selectedSite
      : 'all'

  const query = search.trim().toLowerCase()
  const searchFilteredRows = useMemo(() => {
    if (!query) return analyzedRows
    return analyzedRows.filter(
      (item) =>
        item.row.name.toLowerCase().includes(query) ||
        item.row.description.toLowerCase().includes(query) ||
        (item.resolved.site ?? '').toLowerCase().includes(query) ||
        (item.resolved.downstreamGroup ?? '').toLowerCase().includes(query)
    )
  }, [analyzedRows, query])

  const searchCounts = useMemo(() => {
    const counts = new Map<string, number>()
    for (const item of searchFilteredRows) {
      counts.set(item.bucketKey, (counts.get(item.bucketKey) ?? 0) + 1)
    }
    return counts
  }, [searchFilteredRows])

  const visibleSections = useMemo(() => {
    const candidateKeys =
      effectiveSelectedSite === 'all' ? allSiteKeys : [effectiveSelectedSite]
    return candidateKeys
      .map((key) => ({
        meta: buildDownstreamSiteMeta(key, props.dispatcherConfig),
        items: searchFilteredRows.filter((item) => item.bucketKey === key),
      }))
      .filter((section) => !query || section.items.length > 0)
  }, [
    allSiteKeys,
    effectiveSelectedSite,
    props.dispatcherConfig,
    query,
    searchFilteredRows,
  ])

  const addRowForPrefix = useCallback(
    (siteKey: string, prefix: string, separator: string) => {
      setSearch('')
      setCollapsedSites((prev) => ({ ...prev, [siteKey]: false }))
      const existingNames = new Set(rows.map((row) => row.name))
      const name = nextAvailableGroupName(
        existingNames,
        `${prefix}${separator}`
      )
      emitRows([
        {
          _id: createGroupPricingId(),
          name,
          ratio: '1',
          topupRatio: '',
          selectable: true,
          description: '',
        },
        ...rows,
      ])
    },
    [emitRows, rows]
  )

  const addRow = useCallback(() => {
    setSearch('')
    const existingNames = new Set(rows.map((row) => row.name))

    if (
      hasDownstreamGroups &&
      effectiveSelectedSite !== 'all' &&
      effectiveSelectedSite !== OTHER_SITE_KEY
    ) {
      const defaultPrefix = getDefaultPrefixForDownstream(
        props.dispatcherConfig,
        effectiveSelectedSite
      )
      if (defaultPrefix) {
        const separator = props.dispatcherConfig?.route_separator || '-'
        setCollapsedSites((prev) => ({
          ...prev,
          [effectiveSelectedSite]: false,
        }))
        const name = nextAvailableGroupName(
          existingNames,
          `${defaultPrefix}${separator}`
        )
        emitRows([
          {
            _id: createGroupPricingId(),
            name,
            ratio: '1',
            topupRatio: '',
            selectable: true,
            description: '',
          },
          ...rows,
        ])
        return
      }
      setSelectedSite('all')
    }

    setCollapsedSites((prev) => ({ ...prev, [OTHER_SITE_KEY]: false }))
    const name = nextAvailableGroupName(existingNames)
    emitRows([
      {
        _id: createGroupPricingId(),
        name,
        ratio: '1',
        topupRatio: '',
        selectable: true,
        description: '',
      },
      ...rows,
    ])
  }, [
    emitRows,
    rows,
    hasDownstreamGroups,
    effectiveSelectedSite,
    props.dispatcherConfig,
  ])

  const allVisibleCollapsed =
    visibleSections.length > 0 &&
    visibleSections.every((section) =>
      Boolean(collapsedSites[section.meta.key])
    )

  const handleToggleAll = useCallback(() => {
    const nextCollapsed = !allVisibleCollapsed
    setCollapsedSites((prev) => {
      const next = { ...prev }
      for (const section of visibleSections) {
        next[section.meta.key] = nextCollapsed
      }
      return next
    })
  }, [allVisibleCollapsed, visibleSections])

  const showCollapseToggle =
    hasDownstreamGroups &&
    effectiveSelectedSite === 'all' &&
    !query &&
    visibleSections.length > 1

  const routingMode = props.dispatcherConfig?.routing_mode

  const buildColumns = useCallback(
    (): StaticDataTableColumn<AnalyzedGroupRow>[] => [
      {
        id: 'group',
        header: t('Group name'),
        className: 'min-w-40',
        cell: (item) => {
          const row = item.row
          const showResolvedGroup = Boolean(
            item.resolved.site &&
            item.resolved.downstreamGroup &&
            (item.resolved.viaDirectRoute || routingMode === 'exact')
          )
          return (
            <div>
              <Input
                value={row.name}
                aria-label={t('Group name')}
                onFocus={() =>
                  setEditingRowPin({
                    rowId: row._id,
                    bucketKey: item.bucketKey,
                  })
                }
                onBlur={() =>
                  setEditingRowPin((prev) =>
                    prev?.rowId === row._id ? null : prev
                  )
                }
                onChange={(event) =>
                  updateRow(row._id, 'name', event.target.value)
                }
                aria-invalid={duplicateNames.includes(row.name.trim())}
              />
              {showResolvedGroup && (
                <span className='text-muted-foreground mt-1 block truncate text-xs'>
                  {t('Downstream group')}: {item.resolved.downstreamGroup}
                </span>
              )}
            </div>
          )
        },
      },
      {
        id: 'ratio',
        header: t('Ratio'),
        className: 'w-28',
        cell: (item) => (
          <Input
            type='number'
            min={0}
            step={0.0001}
            value={item.row.ratio}
            aria-label={t('Ratio')}
            onChange={(event) =>
              updateRow(item.row._id, 'ratio', event.target.value)
            }
          />
        ),
      },
      {
        id: 'topup-ratio',
        header: t('Top-up ratio'),
        className: 'w-28',
        cell: (item) => (
          <Input
            type='number'
            min={0}
            step={0.0001}
            value={item.row.topupRatio}
            aria-label={t('Top-up ratio')}
            placeholder={t('Not set')}
            onChange={(event) =>
              updateRow(item.row._id, 'topupRatio', event.target.value)
            }
          />
        ),
      },
      {
        id: 'selectable',
        header: t('User selectable'),
        className: 'w-28 text-center',
        cell: (item) => (
          <div className='flex justify-center'>
            <Checkbox
              checked={item.row.selectable}
              onCheckedChange={(checked) =>
                updateRow(item.row._id, 'selectable', checked === true)
              }
              aria-label={t('User selectable')}
            />
          </div>
        ),
      },
      {
        id: 'description',
        header: t('Description'),
        className: 'min-w-56',
        cell: (item) =>
          item.row.selectable ? (
            <Input
              value={item.row.description}
              aria-label={t('Group description')}
              placeholder={t('Group description')}
              onChange={(event) =>
                updateRow(item.row._id, 'description', event.target.value)
              }
            />
          ) : (
            <span className='text-muted-foreground px-3 text-sm'>-</span>
          ),
      },
      {
        id: 'actions',
        header: t('Actions'),
        className: 'text-right',
        cellClassName: 'text-right',
        cell: (item) => (
          <div className='flex justify-end gap-1'>
            <Button
              type='button'
              variant='ghost'
              size='sm'
              onClick={() => onShowDetail(item.row.name.trim())}
              disabled={!item.row.name.trim()}
              aria-label={t('Details')}
            >
              <Info className='h-4 w-4' />
            </Button>
            <Button
              type='button'
              variant='ghost'
              size='sm'
              onClick={() => removeRow(item.row._id)}
              aria-label={t('Delete')}
            >
              <Trash2 className='h-4 w-4' />
            </Button>
          </div>
        ),
      },
    ],
    [duplicateNames, onShowDetail, removeRow, routingMode, t, updateRow]
  )

  const columns = useMemo(() => buildColumns(), [buildColumns])

  let tableBody: ReactNode
  if (!hasDownstreamGroups) {
    tableBody = (
      <StaticDataTable
        tableClassName='min-w-[760px]'
        tableProps={{ 'aria-label': t('Pricing groups') }}
        data={searchFilteredRows}
        getRowKey={(item) => item.row._id}
        emptyClassName='text-muted-foreground h-20 text-sm'
        emptyContent={
          <EmptyState
            className='min-h-40'
            title={
              query
                ? t('No results found')
                : t('No groups yet. Add a group to get started.')
            }
            action={
              query ? (
                <Button
                  type='button'
                  variant='outline'
                  size='sm'
                  onClick={() => setSearch('')}
                >
                  {t('Clear search')}
                </Button>
              ) : undefined
            }
          />
        }
        columns={columns}
      />
    )
  } else if (visibleSections.length === 0) {
    tableBody = (
      <EmptyState
        className='min-h-40 rounded-lg border'
        title={t('No results found')}
        action={
          <Button
            type='button'
            variant='outline'
            size='sm'
            onClick={() => {
              setSearch('')
              setSelectedSite('all')
            }}
          >
            {query ? t('Clear search') : t('Clear filters')}
          </Button>
        }
      />
    )
  } else {
    tableBody = (
      <div className='space-y-3'>
        {visibleSections.map((section) => {
          const { meta, items } = section
          const sectionPrefix = meta.defaultPrefix
          const isOpen =
            effectiveSelectedSite !== 'all' ||
            Boolean(query) ||
            !collapsedSites[meta.key]
          return (
            <Collapsible
              key={meta.key}
              open={isOpen}
              onOpenChange={(open) => {
                if (effectiveSelectedSite !== 'all' || query) return
                setCollapsedSites((prev) => ({
                  ...prev,
                  [meta.key]: !open,
                }))
              }}
            >
              <div className='overflow-hidden rounded-lg border'>
                <div className='bg-muted/30 flex flex-wrap items-center justify-between gap-2 px-3 py-2'>
                  <CollapsibleTrigger
                    render={
                      <Button
                        type='button'
                        variant='ghost'
                        size='sm'
                        className='h-auto min-w-0 justify-start gap-2 px-1.5 py-1 text-left whitespace-normal'
                      />
                    }
                    aria-label={
                      meta.site
                        ? t('Toggle {{site}} groups', { site: meta.site })
                        : t('Toggle other groups')
                    }
                  >
                    <ChevronDown
                      className={cn(
                        'size-4 shrink-0 transition-transform',
                        !isOpen && '-rotate-90'
                      )}
                      aria-hidden='true'
                    />
                    {meta.site ? (
                      <StatusBadge
                        autoColor={meta.site}
                        label={meta.site}
                        showDot
                        copyable={false}
                        className='bg-background border px-2 py-0.5 text-xs font-semibold'
                      />
                    ) : (
                      <StatusBadge
                        variant='neutral'
                        label={t('Other groups')}
                        showDot
                        copyable={false}
                        className='bg-background border px-2 py-0.5 text-xs font-semibold'
                      />
                    )}
                    {meta.siteDisabled && (
                      <Badge
                        variant='outline'
                        className='text-muted-foreground text-xs'
                      >
                        {t('Disabled')}
                      </Badge>
                    )}
                    {meta.baseHost && (
                      <span className='text-muted-foreground hidden max-w-52 truncate text-xs sm:inline'>
                        {meta.baseHost}
                      </span>
                    )}
                    <span className='text-muted-foreground text-xs tabular-nums'>
                      ({formatNumber(items.length, locale)})
                    </span>
                  </CollapsibleTrigger>

                  {meta.site && sectionPrefix && (
                    <Button
                      type='button'
                      variant='ghost'
                      size='sm'
                      className='h-7 px-2 text-xs'
                      aria-label={t('Add group to {{site}}', {
                        site: meta.site,
                      })}
                      onClick={() =>
                        addRowForPrefix(meta.key, sectionPrefix, meta.separator)
                      }
                    >
                      <Plus className='mr-1 h-3.5 w-3.5' aria-hidden='true' />
                      {t('Add group')}
                    </Button>
                  )}
                </div>

                <CollapsibleContent>
                  <div className='border-t'>
                    <StaticDataTable
                      className='rounded-none border-0'
                      tableClassName='min-w-[760px]'
                      tableProps={{
                        'aria-label': meta.site
                          ? t('Pricing groups for {{site}}', {
                              site: meta.site,
                            })
                          : t('Other pricing groups'),
                      }}
                      data={items}
                      getRowKey={(item) => item.row._id}
                      columns={columns}
                    />
                  </div>
                </CollapsibleContent>
              </div>
            </Collapsible>
          )
        })}
      </div>
    )
  }

  return (
    <Card className={sectionCardClassName}>
      <CardHeader className={sectionHeaderClassName}>
        <div className='flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between'>
          <div>
            <CardTitle>{t('Pricing groups')}</CardTitle>
            <CardDescription>
              {t(
                'All group names live here. Ratio applies when calls are billed as this group; top-up ratio applies to users whose account is in this group.'
              )}
            </CardDescription>
          </div>
          <Button
            type='button'
            onClick={addRow}
            size='sm'
            className='sm:self-start'
          >
            <Plus className='mr-2 h-4 w-4' />
            {t('Add group')}
          </Button>
        </div>
      </CardHeader>
      <CardContent>
        <div className='flex min-w-0 flex-col gap-4'>
          <div className='flex flex-wrap items-center justify-between gap-3'>
            <InputGroup className='max-w-sm'>
              <InputGroupAddon>
                <Search aria-hidden='true' />
              </InputGroupAddon>
              <InputGroupInput
                value={search}
                onChange={(event) => setSearch(event.target.value)}
                aria-label={t('Search groups by name or description')}
                placeholder={t('Search groups by name or description')}
              />
              {search && (
                <InputGroupAddon align='inline-end'>
                  <InputGroupButton
                    size='icon-xs'
                    aria-label={t('Clear search')}
                    onClick={() => setSearch('')}
                  >
                    <X aria-hidden='true' />
                  </InputGroupButton>
                </InputGroupAddon>
              )}
            </InputGroup>

            {showCollapseToggle && (
              <Button
                type='button'
                variant='outline'
                size='sm'
                onClick={handleToggleAll}
              >
                {allVisibleCollapsed ? t('Expand All') : t('Collapse All')}
              </Button>
            )}
          </div>

          {hasDownstreamGroups && (
            <div
              role='group'
              aria-label={t('Filter by downstream site')}
              className='flex flex-wrap items-center gap-1.5'
            >
              <Button
                type='button'
                variant={
                  effectiveSelectedSite === 'all' ? 'secondary' : 'outline'
                }
                size='sm'
                className='h-7 text-xs'
                aria-pressed={effectiveSelectedSite === 'all'}
                onClick={() => setSelectedSite('all')}
              >
                {t('All')} (
                <span className='tabular-nums'>
                  {formatNumber(searchFilteredRows.length, locale)}
                </span>
                )
              </Button>
              {allSiteKeys.map((siteKey) => {
                const count = searchCounts.get(siteKey) ?? 0
                const isSelected = effectiveSelectedSite === siteKey
                return (
                  <Button
                    key={siteKey}
                    type='button'
                    variant={isSelected ? 'secondary' : 'outline'}
                    size='sm'
                    className='h-7 gap-1.5 text-xs'
                    aria-pressed={isSelected}
                    onClick={() => setSelectedSite(siteKey)}
                  >
                    <span
                      className={cn(
                        'size-1.5 shrink-0 rounded-full',
                        getSiteDotClass(siteKey)
                      )}
                      aria-hidden='true'
                    />
                    <span>
                      {siteKey === OTHER_SITE_KEY ? t('Other groups') : siteKey}
                    </span>
                    <span className='text-muted-foreground tabular-nums'>
                      ({formatNumber(count, locale)})
                    </span>
                  </Button>
                )
              })}
            </div>
          )}

          {tableBody}

          {duplicateNames.length > 0 && (
            <p className='text-destructive text-sm'>
              {t('Duplicate group names: {{names}}', {
                names: duplicateNames.join(', '),
              })}
            </p>
          )}
        </div>
      </CardContent>
    </Card>
  )
}
