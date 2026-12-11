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
import type {
  DispatcherConfig,
  DispatcherDownstreamConfig,
} from '../operations/dispatcher-api'

export const OTHER_SITE_KEY = '__other__'

export type ResolvedGroupDownstream = {
  site: string | null
  downstreamGroup: string | null
  prefix: string | null
  siteDisabled: boolean
  baseHost: string | null
  viaDirectRoute: boolean
}

export type DownstreamSiteMeta = {
  key: string
  site: string | null
  baseHost: string | null
  siteDisabled: boolean
  defaultPrefix: string | null
  separator: string
}

const UNMATCHED_GROUP: ResolvedGroupDownstream = {
  site: null,
  downstreamGroup: null,
  prefix: null,
  siteDisabled: false,
  baseHost: null,
  viaDirectRoute: false,
}

export function parseHostLabel(baseUrl?: string): string | null {
  const trimmed = baseUrl?.trim()
  if (!trimmed) return null
  try {
    const parsed = new URL(trimmed)
    return parsed.host || null
  } catch {
    return null
  }
}

export function getDefaultPrefixForDownstream(
  config: DispatcherConfig | null | undefined,
  site: string
): string | null {
  if (!config || config.routing_mode === 'exact') return null
  const prefixes: string[] = []
  for (const [prefix, target] of Object.entries(config.route_prefixes ?? {})) {
    if (target === site) {
      prefixes.push(prefix)
    }
  }
  if (prefixes.length === 0) return null
  prefixes.sort()
  return prefixes[0]
}

function buildDownstreamMap(
  config?: DispatcherConfig | null
): Map<string, DispatcherDownstreamConfig> {
  const map = new Map<string, DispatcherDownstreamConfig>()
  for (const ds of config?.downstreams ?? []) {
    if (ds.name) {
      map.set(ds.name, ds)
    }
  }
  return map
}

export function resolveGroupDownstream(
  groupName: string,
  config?: DispatcherConfig | null
): ResolvedGroupDownstream {
  const trimmed = groupName.trim()
  if (!trimmed || !config) return UNMATCHED_GROUP

  const deadGroup = config.usage_dead_group?.trim()
  if (deadGroup && trimmed === deadGroup) return UNMATCHED_GROUP

  const downstreamMap = buildDownstreamMap(config)

  if (config.routing_mode === 'exact') {
    const matched = (config.routes ?? []).find(
      (route) => route.match_group === trimmed
    )
    if (!matched) return UNMATCHED_GROUP
    const ds = downstreamMap.get(matched.downstream)
    return {
      site: matched.downstream,
      downstreamGroup: matched.downstream_group,
      prefix: null,
      siteDisabled: ds ? !ds.enabled : false,
      baseHost: parseHostLabel(ds?.base_url),
      viaDirectRoute: false,
    }
  }

  const directTarget = config.route_direct?.[trimmed]?.trim() || ''
  const effective = directTarget || trimmed
  const sep = config.route_separator || '-'
  const sepIdx = effective.indexOf(sep)
  if (sepIdx <= 0 || sepIdx >= effective.length - sep.length) {
    return UNMATCHED_GROUP
  }

  const prefix = effective.slice(0, sepIdx)
  const suffix = effective.slice(sepIdx + sep.length)
  if (!suffix) return UNMATCHED_GROUP

  const dsName = config.route_prefixes?.[prefix]
  if (!dsName) return UNMATCHED_GROUP

  const ds = downstreamMap.get(dsName)
  return {
    site: dsName,
    downstreamGroup: suffix,
    prefix,
    siteDisabled: ds ? !ds.enabled : false,
    baseHost: parseHostLabel(ds?.base_url),
    viaDirectRoute: Boolean(directTarget),
  }
}

export function orderDownstreamSiteKeys(
  siteKeys: Iterable<string>,
  config?: DispatcherConfig | null
): string[] {
  const unique = new Set(siteKeys)
  const hasOther = unique.delete(OTHER_SITE_KEY)

  const configuredOrder = new Map<string, number>()
  ;(config?.downstreams ?? []).forEach((ds, index) => {
    if (ds.name && !configuredOrder.has(ds.name)) {
      configuredOrder.set(ds.name, index)
    }
  })

  const sortedSites = [...unique].sort((a, b) => {
    const aIndex = configuredOrder.get(a)
    const bIndex = configuredOrder.get(b)
    if (aIndex !== undefined && bIndex !== undefined) {
      return aIndex - bIndex
    }
    if (aIndex !== undefined) return -1
    if (bIndex !== undefined) return 1
    return a.localeCompare(b)
  })

  if (hasOther) {
    sortedSites.push(OTHER_SITE_KEY)
  }

  return sortedSites
}

export function buildDownstreamSiteMeta(
  key: string,
  config?: DispatcherConfig | null
): DownstreamSiteMeta {
  const separator = config?.route_separator || '-'
  if (key === OTHER_SITE_KEY) {
    return {
      key: OTHER_SITE_KEY,
      site: null,
      baseHost: null,
      siteDisabled: false,
      defaultPrefix: null,
      separator,
    }
  }

  const ds = (config?.downstreams ?? []).find((item) => item.name === key)
  return {
    key,
    site: key,
    baseHost: parseHostLabel(ds?.base_url),
    siteDisabled: ds ? !ds.enabled : false,
    defaultPrefix: getDefaultPrefixForDownstream(config, key),
    separator,
  }
}
