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
  model_whitelists?: Record<string, string[]>
  statistics_mode: 'data' | 'log_stat' | 'none'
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
  openai_sync_enabled: boolean
  openai_sync_interval_seconds: number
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
  model_whitelists?: Record<string, string[]>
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
  last_openai_probe_at?: number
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
  | 'openai_probe'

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
  startTimestamp?: number
  endTimestamp?: number
}

export type DispatcherChannelSyncEvent =
  | 'quota_changed'
  | 'marked_dead'
  | 'reactivated'
  | 'settled'
  | 'finalized'
  | 'ban_updated'
  | 'ban_recheck'
  | 'post_ban_monitor'
  | 'fetch_failed'

/**
 * Rows from the 'own' scope (non-root channel owners) omit sync_log_id,
 * remote_channel_name and details, and carry a fixed English error_message
 * that is an i18n key.
 */
export type DispatcherChannelSyncLog = {
  id: number
  sync_log_id?: number
  sync_type: DispatcherSyncType | string
  trigger_source: DispatcherSyncTriggerSource | string
  synced_at: number
  channel_id: number
  channel_name: string
  creator_username?: string
  creator_parent_username?: string
  downstream: string
  downstream_group: string
  remote_channel_id: number
  remote_channel_name?: string
  source_table: string
  status: 'success' | 'failed' | string
  event: DispatcherChannelSyncEvent | string
  prev_used_quota: number | null
  used_quota: number | null
  delta_quota: number
  remote_status: number | null
  ban_reason: string
  ban_time: number | null
  error_message: string
  details?: string
}

export type DispatcherChannelSyncLogSummary = {
  total_delta_quota: number
  failed_count: number
  dead_count: number
}

export type DispatcherChannelSyncLogPage = {
  page: number
  page_size: number
  total: number
  items: DispatcherChannelSyncLog[]
  summary: DispatcherChannelSyncLogSummary
  downstreams: string[]
  creator_usernames?: string[]
  creator_parents?: Record<string, string>
}

export type DispatcherChannelSyncLogsParams = {
  page?: number
  pageSize?: number
  syncLogId?: number
  syncType?: string
  triggerSource?: string
  status?: string
  event?: string
  downstream?: string
  downstreamGroup?: string
  sourceTable?: string
  remoteStatus?: number
  channelId?: number
  remoteChannelId?: number
  creatorParentUsername?: string
  creatorUsername?: string
  keyword?: string
  onlyDelta?: boolean
  startTimestamp?: number
  endTimestamp?: number
}

export type DispatcherPushAction = 'create' | 'update_group' | 'repush' | 'bind'

export type DispatcherPushStatus = 'success' | 'retry' | 'failed' | 'skipped'

export type DispatcherPushEvent =
  | 'created'
  | 'deduplicated'
  | 'recovered'
  | 'group_updated'
  | 'repush_reset'
  | 'bound'
  | 'retry'
  | 'exhausted'
  | 'archived'
  | 'blocked'
  | 'bind_failed'

export type DispatcherPushLog = {
  id: number
  pushed_at: number
  trigger_source: DispatcherSyncTriggerSource | string
  action: DispatcherPushAction | string
  event: DispatcherPushEvent | string
  status: DispatcherPushStatus | string
  stage: string
  channel_id: number
  channel_name: string
  creator_username?: string
  creator_parent_username?: string
  downstream: string
  downstream_group: string
  remote_channel_id: number
  remote_channel_name: string
  attempt: number
  http_status: number
  duration_ms: number
  node_name: string
  error_message: string
  details?: string
}

export type DispatcherPushLogSummary = {
  success_count: number
  retry_count: number
  failed_count: number
}

export type DispatcherPushLogPage = {
  page: number
  page_size: number
  total: number
  items: DispatcherPushLog[]
  summary: DispatcherPushLogSummary
  downstreams: string[]
  creator_usernames?: string[]
  creator_parents?: Record<string, string>
}

export type DispatcherPushLogsParams = {
  page?: number
  pageSize?: number
  action?: string
  event?: string
  status?: string
  triggerSource?: string
  downstream?: string
  downstreamGroup?: string
  channelId?: number
  remoteChannelId?: number
  creatorParentUsername?: string
  creatorUsername?: string
  keyword?: string
  startTimestamp?: number
  endTimestamp?: number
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

export const DISPATCHER_CHANNEL_SYNC_LOGS_QUERY_KEY = [
  'usage-logs',
  'dispatcher-channel-sync-logs',
] as const

export const DISPATCHER_PUSH_LOGS_QUERY_KEY = [
  'usage-logs',
  'dispatcher-push-logs',
] as const

export async function getDispatcherPushLogs(
  params: DispatcherPushLogsParams = {}
): Promise<DispatcherPushLogPage> {
  const query: Record<string, string | number> = {
    p: params.page ?? 1,
    page_size: params.pageSize ?? 20,
  }
  if (params.action) query.action = params.action
  if (params.event) query.event = params.event
  if (params.status) query.status = params.status
  if (params.triggerSource) query.trigger_source = params.triggerSource
  if (params.downstream) query.downstream = params.downstream
  if (params.downstreamGroup) query.downstream_group = params.downstreamGroup
  if (params.channelId) query.channel_id = params.channelId
  if (params.remoteChannelId) query.remote_channel_id = params.remoteChannelId
  if (params.creatorParentUsername) {
    query.creator_parent_username = params.creatorParentUsername
  }
  if (params.creatorUsername) query.creator_username = params.creatorUsername
  if (params.keyword) query.keyword = params.keyword
  if (params.startTimestamp) query.start_timestamp = params.startTimestamp
  if (params.endTimestamp) query.end_timestamp = params.endTimestamp

  const response = await api.get<ServerResponse<DispatcherPushLogPage>>(
    '/api/dispatcher/push-logs',
    { params: query }
  )
  const data = requireServerSuccess(response.data).data
  return {
    page: data?.page ?? 1,
    page_size: data?.page_size ?? params.pageSize ?? 20,
    total: data?.total ?? 0,
    items: Array.isArray(data?.items) ? data.items : [],
    summary: data?.summary ?? {
      success_count: 0,
      retry_count: 0,
      failed_count: 0,
    },
    downstreams: Array.isArray(data?.downstreams) ? data.downstreams : [],
    creator_usernames: Array.isArray(data?.creator_usernames)
      ? data.creator_usernames
      : [],
    creator_parents: data?.creator_parents ?? {},
  }
}

/** 'all' is the Root view; 'own' is the trimmed view of the caller's channels. */
export type ChannelSyncLogScope = 'all' | 'own'

export async function getDispatcherChannelSyncLogs(
  params: DispatcherChannelSyncLogsParams = {},
  scope: ChannelSyncLogScope = 'all'
): Promise<DispatcherChannelSyncLogPage> {
  const query: Record<string, string | number | boolean> = {
    p: params.page ?? 1,
    page_size: params.pageSize ?? 20,
  }
  if (params.syncLogId) query.sync_log_id = params.syncLogId
  if (params.syncType) query.sync_type = params.syncType
  if (params.triggerSource) query.trigger_source = params.triggerSource
  if (params.status) query.status = params.status
  if (params.event) query.event = params.event
  if (params.downstream) query.downstream = params.downstream
  if (params.downstreamGroup) query.downstream_group = params.downstreamGroup
  if (params.sourceTable) query.source_table = params.sourceTable
  if (params.remoteStatus) query.remote_status = params.remoteStatus
  if (params.channelId) query.channel_id = params.channelId
  if (params.remoteChannelId) query.remote_channel_id = params.remoteChannelId
  if (params.creatorParentUsername) {
    query.creator_parent_username = params.creatorParentUsername
  }
  if (params.creatorUsername) query.creator_username = params.creatorUsername
  if (params.keyword) query.keyword = params.keyword
  if (params.onlyDelta) query.only_delta = true
  if (params.startTimestamp) query.start_timestamp = params.startTimestamp
  if (params.endTimestamp) query.end_timestamp = params.endTimestamp

  const response = await api.get<ServerResponse<DispatcherChannelSyncLogPage>>(
    scope === 'own'
      ? '/api/channel/sync-logs'
      : '/api/dispatcher/channel-sync-logs',
    { params: query }
  )
  const data = requireServerSuccess(response.data).data
  return {
    page: data?.page ?? 1,
    page_size: data?.page_size ?? params.pageSize ?? 20,
    total: data?.total ?? 0,
    items: Array.isArray(data?.items) ? data.items : [],
    summary: data?.summary ?? {
      total_delta_quota: 0,
      failed_count: 0,
      dead_count: 0,
    },
    downstreams: Array.isArray(data?.downstreams) ? data.downstreams : [],
    creator_usernames: Array.isArray(data?.creator_usernames)
      ? data.creator_usernames
      : [],
    creator_parents: data?.creator_parents ?? {},
  }
}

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
  if (params.startTimestamp) query.start_timestamp = params.startTimestamp
  if (params.endTimestamp) query.end_timestamp = params.endTimestamp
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
