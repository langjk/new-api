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
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

export type DispatcherDownstreamConfig = {
  name: string
  base_url: string
  auth_mode: 'token' | 'bearer' | 'cookie'
  token?: string
  token_configured?: boolean
  user_id: string
  send_user_header: boolean
  enabled: boolean
  proxy: string
  overrides?: Record<string, unknown>
  statistics_mode: 'data' | 'log_stat'
}

export type DispatcherExactRoute = {
  match_group: string
  downstream: string
  downstream_group: string
}

export type DispatcherConfig = {
  revision: string
  enabled: boolean
  poll_interval_seconds: number
  delivery_batch: number
  retry_max_attempts: number
  retry_base_delay_seconds: number
  retry_max_delay_seconds: number
  idempotency_name_check: boolean
  usage_sync_enabled: boolean
  usage_sync_interval_seconds: number
  usage_dead_handling: boolean
  usage_dead_group: string
  dispatch_info_enabled: boolean
  quota_per_unit: number
  group_sync_enabled: boolean
  group_sync_interval_seconds: number
  group_sync_default_ratio: number
  group_sync_skip: string[]
  azure_sync_enabled: boolean
  azure_sync_interval_seconds: number
  azure_default_api_version: string
  azure_guard_enabled: boolean
  azure_guard_keyword: string
  azure_guard_min_tier: number
  dashboard_sync_enabled: boolean
  dashboard_sync_interval_seconds: number
  routing_mode: 'prefix' | 'exact'
  route_separator: string
  route_prefixes: Record<string, string>
  route_direct: Record<string, string>
  route_type: Record<string, string>
  routes: DispatcherExactRoute[]
  unmatched_policy: 'skip' | 'error'
  transform_name_prefix: string
  downstreams: DispatcherDownstreamConfig[]
}

export type DispatcherRuntimeStatus = {
  enabled: boolean
  running: boolean
  counts: Record<string, number>
  last_tick_at: number
  last_usage_sync_at: number
  last_man_usage_sync_at: number
  last_dashboard_sync_at: number
  last_group_sync_at: number
  last_azure_probe_at: number
  last_error: string
}

export type DispatcherConfigPayload = {
  config: DispatcherConfig
  status: DispatcherRuntimeStatus
}

export type DispatcherAction =
  | 'tick'
  | 'usage_sync'
  | 'dashboard_sync'
  | 'group_sync'
  | 'azure_probe'

export type DownstreamTestResult = {
  reachable: boolean
  latency_ms: number
  group_count: number
  message: string
}

export type DispatcherSyncType =
  | 'usage_sync'
  | 'man_usage_sync'
  | 'dashboard_sync'

export type DispatcherSyncStatus = 'success' | 'partial' | 'failed'

export type DispatcherSyncTriggerSource = 'scheduled' | 'manual'

export type DispatcherSyncLog = {
  id: number
  sync_type: DispatcherSyncType | string
  trigger_source: DispatcherSyncTriggerSource | string
  status: DispatcherSyncStatus | string
  started_at: number
  duration_ms: number
  target_count: number
  success_count: number
  failed_count: number
  updated_count: number
  node_name: string
  summary: string
  error_message: string
  details: string
}

export type DispatcherSyncLogPage = {
  page: number
  page_size: number
  total: number
  items: DispatcherSyncLog[]
}

export type DispatcherSyncLogsParams = {
  page?: number
  pageSize?: number
  syncType?: string
  status?: string
  triggerSource?: string
}

type ServerResponse<T> = {
  success: boolean
  message: string
  data: T
}

export async function getDispatcherConfig(): Promise<DispatcherConfigPayload> {
  const response = await api.get<ServerResponse<DispatcherConfigPayload>>(
    '/api/dispatcher/config'
  )
  return requireServerSuccess(response.data).data
}

export async function saveDispatcherConfig(
  config: DispatcherConfig
): Promise<DispatcherConfig> {
  const response = await api.put<ServerResponse<{ config: DispatcherConfig }>>(
    '/api/dispatcher/config',
    config
  )
  return requireServerSuccess(response.data).data.config
}

export async function triggerDispatcherAction(
  action: DispatcherAction
): Promise<DispatcherRuntimeStatus> {
  const response = await api.post<ServerResponse<DispatcherRuntimeStatus>>(
    '/api/dispatcher/trigger',
    { action },
    { timeout: 60000 }
  )
  return requireServerSuccess(response.data).data
}

export async function testDispatcherDownstream(
  downstream: DispatcherDownstreamConfig
): Promise<DownstreamTestResult> {
  const response = await api.post<ServerResponse<DownstreamTestResult>>(
    '/api/dispatcher/downstreams/test',
    downstream,
    { timeout: 20000 }
  )
  return requireServerSuccess(response.data).data
}

export async function importDispatcherConfigYAML(payload: {
  yaml: string
  revision: string
  enable: boolean
}): Promise<DispatcherConfig> {
  const response = await api.post<ServerResponse<{ config: DispatcherConfig }>>(
    '/api/dispatcher/import-config',
    payload
  )
  return requireServerSuccess(response.data).data.config
}

export const DISPATCHER_SYNC_LOGS_QUERY_KEY = [
  'system-settings',
  'dispatcher-sync-logs',
] as const

export async function getDispatcherSyncLogs(
  params: DispatcherSyncLogsParams = {}
): Promise<DispatcherSyncLogPage> {
  const query: Record<string, string | number> = {
    p: params.page ?? 1,
    page_size: params.pageSize ?? 10,
  }
  if (params.syncType) query.sync_type = params.syncType
  if (params.status) query.status = params.status
  if (params.triggerSource) query.trigger_source = params.triggerSource
  const response = await api.get<ServerResponse<DispatcherSyncLogPage>>(
    '/api/dispatcher/sync-logs',
    { params: query }
  )
  const data = requireServerSuccess(response.data).data
  return {
    page: data?.page ?? 1,
    page_size: data?.page_size ?? params.pageSize ?? 10,
    total: data?.total ?? 0,
    items: Array.isArray(data?.items) ? data.items : [],
  }
}
